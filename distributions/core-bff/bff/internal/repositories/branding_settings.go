package repositories

// RHAISTRAT-3163 POC: branding an administrator configures via Settings > Branding. One ConfigMap
// per brand, named dashboard-brand-<brand>, lives in the brand namespace (typically the applications
// namespace unless overridden). The dashboard operator provisions it empty and does not mutate its data.
// core-bff loads it via its service account and persists changes only when using the caller's token.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	// Annotation keys core-bff applies to the brand ConfigMap.
	BrandingChangedByAnnotation = "dashboard.opendatahub.io/branding-changed-by"
	BrandingChangedAtAnnotation = "dashboard.opendatahub.io/branding-changed-at"
	// BrandingRevisionAnnotation counts the saves and resets made through the settings API. Writes
	// use optimistic locking, so every write gets a higher number than the one it replaced. Pages
	// compare it to tell a newer brand from an older one; resourceVersions cannot be compared.
	BrandingRevisionAnnotation = "dashboard.opendatahub.io/branding-revision"
	// With BrandingManagedExternallyAnnotation set to "true", an external system (GitOps) controls
	// the brand and core-bff will not apply writes.
	BrandingManagedExternallyAnnotation = "dashboard.opendatahub.io/branding-managed-externally"

	brandingFieldManager = "odh-dashboard"

	// partialMetadataAccept tells the API server to return metadata for the object, not the full body.
	partialMetadataAccept = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1,application/json"
)

// Errors returned when BrandingSettingsStore write operations fail.
var (
	ErrBrandingManagedExternally = errors.New("the branding settings are managed outside the dashboard")
	ErrBrandingIfMatchRequired   = errors.New("an If-Match header is required to change the branding settings")
	ErrBrandingStale             = errors.New("the branding settings changed since they were read")
	// ErrBrandingNotSetUp indicates the brand ConfigMap is missing; the dashboard operator is expected to create it.
	ErrBrandingNotSetUp = errors.New("the brand ConfigMap is missing; the dashboard operator is re-creating it, so try again in a few seconds")
	// ErrBrandingWriteForbidden indicates the API rejected the update when authenticated as the caller's token.
	ErrBrandingWriteForbidden = errors.New("your account is not allowed to change the brand settings")
)

// BrandingContent carries what an admin posts: textual fields plus raw bytes keyed like ConfigMap entries
// (e.g. logo-light.svg).
type BrandingContent struct {
	ProductName string
	PortalName  string
	AboutText   string
	Files       map[string][]byte
}

// StoredBranding mirrors the brand ConfigMap after a read. Data and BinaryData are untouched maps for
// branding.ParseStored; BrandingContent projects the same payload into typed fields.
type StoredBranding struct {
	BrandingContent
	Data       map[string]string
	BinaryData map[string][]byte
	ChangedBy  string
	ChangedAt  string
	// Revision is BrandingRevisionAnnotation: 0 when the brand was never written through the
	// settings API (or the annotation was removed).
	Revision          int64
	ManagedExternally bool
	ResourceVersion   string
	// WriteIdentity is the user name the API server reports, through a SelfSubjectReview, for the
	// same client that made this write. Empty for reads, for a skipped write, where the review is
	// not used (xKS) and when the review fails; the write itself has succeeded either way.
	WriteIdentity string
}

// Empty is true when the ConfigMap contains no branding payload.
func (s *StoredBranding) Empty() bool {
	return s == nil || (len(s.Data) == 0 && len(s.BinaryData) == 0)
}

// BrandingSettingsStore loads and persists brand ConfigMaps. It does not validate brand names;
// callers must supply names that branding.Known allows.
type BrandingSettingsStore interface {
	// Version fetches resourceVersion from a metadata-only GET using the service account, or ""
	// if the ConfigMap is missing.
	Version(ctx context.Context, brand string) (string, error)
	// Get loads the brand ConfigMap with the service account; returns nil when absent.
	Get(ctx context.Context, brand string) (*StoredBranding, error)
	// Save overwrites the brand from content using the caller's token. ifMatch must match the live
	// resourceVersion.
	Save(ctx context.Context, brand string, content BrandingContent, changedBy, ifMatch string) (*StoredBranding, error)
	// Reset clears the brand ConfigMap via the caller's token without deleting it. No update is sent
	// when the ConfigMap is already empty.
	Reset(ctx context.Context, brand, changedBy, ifMatch string) (*StoredBranding, error)
}

// ConfigMapBrandingSettingsStore implements BrandingSettingsStore against ConfigMaps.
type ConfigMapBrandingSettingsStore struct {
	// sa makes every read: the loader's polls, and the settings API's reads behind the admin gate.
	sa kubernetes.Interface
	// caller supplies the requester's clients; every write uses them and never falls back to sa.
	caller    CallerClientsFunc
	namespace string
	now       func() time.Time
	// versionOf looks up a ConfigMap's resourceVersion, or "" if missing. Swappable in tests because
	// fake clientsets lack a REST client.
	versionOf func(ctx context.Context, cs kubernetes.Interface, namespace, name string) (string, error)
	// reviewWriter makes write report WriteIdentity with a SelfSubjectReview on the write client.
	reviewWriter bool
}

var _ BrandingSettingsStore = (*ConfigMapBrandingSettingsStore)(nil)

// reviewWriter turns on the SelfSubjectReview that reports a write's identity (OpenShift).
func newBrandingSettingsStore(sa kubernetes.Interface, caller CallerClientsFunc, namespace string, reviewWriter bool) *ConfigMapBrandingSettingsStore {
	return &ConfigMapBrandingSettingsStore{sa: sa, caller: caller, namespace: namespace, now: time.Now,
		versionOf: configMapMetadataVersion, reviewWriter: reviewWriter}
}

// Namespace is where brand ConfigMaps are stored.
func (s *ConfigMapBrandingSettingsStore) Namespace() string { return s.namespace }

// configMapMetadataVersion requests a ConfigMap as PartialObjectMetadata so polling does not pull data fields.
func configMapMetadataVersion(ctx context.Context, cs kubernetes.Interface, namespace, name string) (string, error) {
	raw, err := cs.CoreV1().RESTClient().Get().
		Namespace(namespace).Resource("configmaps").Name(name).
		SetHeader("Accept", partialMetadataAccept).
		Do(ctx).Raw()
	if k8serrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get ConfigMap %s metadata: %w", name, err)
	}
	var meta metav1.PartialObjectMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", fmt.Errorf("decode ConfigMap %s metadata: %w", name, err)
	}
	return meta.ResourceVersion, nil
}

// Version implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Version(ctx context.Context, brand string) (string, error) {
	if s.sa == nil {
		return "", fmt.Errorf("service account clientset not available")
	}
	return s.versionOf(ctx, s.sa, s.namespace, branding.ConfigMapName(brand))
}

// Get implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Get(ctx context.Context, brand string) (*StoredBranding, error) {
	cm, err := s.read(ctx, brand)
	if err != nil || cm == nil {
		return nil, err
	}
	return storedBranding(cm), nil
}

// Save implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Save(ctx context.Context, brand string, content BrandingContent, changedBy, ifMatch string) (*StoredBranding, error) {
	return s.write(ctx, brand, ifMatch, func(cm *corev1.ConfigMap) bool {
		s.fill(cm, content, changedBy)
		return true
	})
}

// Reset implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Reset(ctx context.Context, brand, changedBy, ifMatch string) (*StoredBranding, error) {
	return s.write(ctx, brand, ifMatch, func(cm *corev1.ConfigMap) bool {
		if len(cm.Data) == 0 && len(cm.BinaryData) == 0 {
			return false
		}
		cm.Data, cm.BinaryData = nil, nil
		s.stamp(cm, changedBy)
		return true
	})
}

// write loads the live ConfigMap with the service account, validates preconditions, invokes change on a
// copy, then patches via the caller's token. change returning false means the write is skipped.
func (s *ConfigMapBrandingSettingsStore) write(ctx context.Context, brand, ifMatch string, change func(*corev1.ConfigMap) bool) (*StoredBranding, error) {
	current, err := s.read(ctx, brand)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, ErrBrandingNotSetUp
	}
	if err := checkBrandingWrite(current, ifMatch); err != nil {
		return nil, err
	}
	// DeepCopy preserves the resourceVersion that satisfied ifMatch; a racing writer then gets a conflict
	// from the API server.
	cm := current.DeepCopy()
	if !change(cm) {
		return storedBranding(current), nil
	}
	cs, err := s.callerTyped(ctx)
	if err != nil {
		return nil, err
	}
	saved, err := cs.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{FieldManager: brandingFieldManager})
	switch {
	case k8serrors.IsForbidden(err):
		return nil, fmt.Errorf("%w: %w", ErrBrandingWriteForbidden, err)
	case k8serrors.IsConflict(err) || k8serrors.IsNotFound(err):
		return nil, ErrBrandingStale
	case err != nil:
		return nil, err
	}
	out := storedBranding(saved)
	if s.reviewWriter {
		out.WriteIdentity = selfReviewUsername(ctx, cs)
	}
	return out, nil
}

// selfReviewUsername asks the API server who cs is. Only the user name is kept; never a token or
// groups. A failed review gives "".
func selfReviewUsername(ctx context.Context, cs kubernetes.Interface) string {
	review, err := cs.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authnv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil || review == nil {
		return ""
	}
	return review.Status.UserInfo.Username
}

func (s *ConfigMapBrandingSettingsStore) callerTyped(ctx context.Context) (kubernetes.Interface, error) {
	if s.caller == nil {
		return nil, fmt.Errorf("%w: no caller client resolver configured", ErrCallerClientsUnavailable)
	}
	typed, _, err := s.caller(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCallerClientsUnavailable, err)
	}
	if typed == nil {
		return nil, fmt.Errorf("%w: caller typed client is nil", ErrCallerClientsUnavailable)
	}
	return typed, nil
}

func (s *ConfigMapBrandingSettingsStore) read(ctx context.Context, brand string) (*corev1.ConfigMap, error) {
	if s.sa == nil {
		return nil, fmt.Errorf("service account clientset not available")
	}
	name := branding.ConfigMapName(brand)
	cm, err := s.sa.CoreV1().ConfigMaps(s.namespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ConfigMap %s: %w", name, err)
	}
	return cm, nil
}

// checkBrandingWrite blocks updates to externally owned brands and applies optimistic locking:
// If-Match must match current.ResourceVersion.
func checkBrandingWrite(current *corev1.ConfigMap, ifMatch string) error {
	switch {
	case isBrandingManagedExternally(current):
		return ErrBrandingManagedExternally
	case ifMatch == "":
		return ErrBrandingIfMatchRequired
	case ifMatch != current.ResourceVersion:
		return ErrBrandingStale
	}
	return nil
}

func isBrandingManagedExternally(cm *corev1.ConfigMap) bool {
	return strings.EqualFold(strings.TrimSpace(cm.Annotations[BrandingManagedExternallyAnnotation]), "true")
}

// fill replaces cm data from content, restricted to branding keys. Existing labels and non-brand
// annotations remain.
func (s *ConfigMapBrandingSettingsStore) fill(cm *corev1.ConfigMap, content BrandingContent, changedBy string) {
	cm.Data = map[string]string{branding.KeyProductName: content.ProductName}
	if content.PortalName != "" {
		cm.Data[branding.KeyPortalName] = content.PortalName
	}
	if content.AboutText != "" {
		cm.Data[branding.KeyAboutText] = content.AboutText
	}
	cm.BinaryData = maps.Clone(content.Files)
	s.stamp(cm, changedBy)
}

func (s *ConfigMapBrandingSettingsStore) stamp(cm *corev1.ConfigMap, changedBy string) {
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[BrandingChangedByAnnotation] = changedBy
	cm.Annotations[BrandingChangedAtAnnotation] = s.now().UTC().Format(time.RFC3339)
	cm.Annotations[BrandingRevisionAnnotation] = strconv.FormatInt(revisionOf(cm)+1, 10)
}

// revisionOf reads BrandingRevisionAnnotation; 0 when it is missing or not a positive number.
func revisionOf(cm *corev1.ConfigMap) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(cm.Annotations[BrandingRevisionAnnotation]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func storedBranding(cm *corev1.ConfigMap) *StoredBranding {
	return &StoredBranding{
		BrandingContent: BrandingContent{
			ProductName: cm.Data[branding.KeyProductName],
			PortalName:  cm.Data[branding.KeyPortalName],
			AboutText:   cm.Data[branding.KeyAboutText],
			Files:       storedBrandingFiles(cm),
		},
		Data:              cm.Data,
		BinaryData:        cm.BinaryData,
		ChangedBy:         cm.Annotations[BrandingChangedByAnnotation],
		ChangedAt:         cm.Annotations[BrandingChangedAtAnnotation],
		Revision:          revisionOf(cm),
		ManagedExternally: isBrandingManagedExternally(cm),
		ResourceVersion:   cm.ResourceVersion,
	}
}

// storedBrandingFiles gathers file-slot entries. UI saves store bytes in binaryData, whereas
// `oc create configmap --from-file` can place a UTF-8 SVG in data; core-bff honors both. Subsequent saves
// route all files through binaryData so a slot never appears in both maps.
func storedBrandingFiles(cm *corev1.ConfigMap) map[string][]byte {
	files := maps.Clone(cm.BinaryData)
	for key, value := range cm.Data {
		if _, isSlot := branding.SlotForKey(key); !isSlot {
			continue
		}
		if _, inBinary := files[key]; inBinary {
			continue
		}
		if files == nil {
			files = map[string][]byte{}
		}
		files[key] = []byte(value)
	}
	return files
}

// ContentSHA256 fingerprints branding for logs without logging raw bytes. Same inputs produce the same
// digest; a nil receiver contributes nothing to the hash.
func (c *BrandingContent) ContentSHA256() string {
	h := sha256.New()
	field := func(kind byte, key string, value []byte) {
		var n [8]byte
		h.Write([]byte{kind})
		binary.BigEndian.PutUint64(n[:], uint64(len(key)))
		h.Write(n[:])
		h.Write([]byte(key))
		binary.BigEndian.PutUint64(n[:], uint64(len(value)))
		h.Write(n[:])
		h.Write(value)
	}
	if c != nil {
		field('d', branding.KeyProductName, []byte(c.ProductName))
		field('d', branding.KeyPortalName, []byte(c.PortalName))
		field('d', branding.KeyAboutText, []byte(c.AboutText))
		for _, key := range slices.Sorted(maps.Keys(c.Files)) {
			field('f', key, c.Files[key])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
