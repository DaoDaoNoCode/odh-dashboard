package repositories

// RHAISTRAT-3163 POC: branding an administrator configures via Settings > Branding. One ConfigMap,
// dashboard-brand-default, lives in the applications namespace. The dashboard operator provisions it empty and does not mutate its data.
// core-bff loads it via its service account and persists changes only when using the caller's token.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	// BrandingChangedAtAnnotation is the annotation core-bff sets to the time of each save or reset.
	BrandingChangedAtAnnotation = "dashboard.opendatahub.io/branding-changed-at"

	brandingFieldManager = "odh-dashboard"

	// partialMetadataAccept tells the API server to return metadata for the object, not the full body.
	partialMetadataAccept = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1,application/json"
)

// Errors returned when BrandingSettingsStore write operations fail.
var (
	ErrBrandingIfMatchRequired = errors.New("an If-Match header is required to change the branding settings")
	ErrBrandingStale           = errors.New("the branding settings changed since they were read")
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
	Data            map[string]string
	BinaryData      map[string][]byte
	ChangedAt       string
	ResourceVersion string
}

// Empty is true when the ConfigMap contains no branding payload.
func (s *StoredBranding) Empty() bool {
	return s == nil || (len(s.Data) == 0 && len(s.BinaryData) == 0)
}

// BrandingSettingsStore loads and persists the brand ConfigMap.
type BrandingSettingsStore interface {
	// Version fetches resourceVersion from a metadata-only GET using the service account, or ""
	// if the ConfigMap is missing.
	Version(ctx context.Context) (string, error)
	// Get loads the brand ConfigMap with the service account; returns nil when absent.
	Get(ctx context.Context) (*StoredBranding, error)
	// Save overwrites the brand from content using the caller's token. ifMatch must match the live
	// resourceVersion.
	Save(ctx context.Context, content BrandingContent, ifMatch string) (*StoredBranding, error)
	// Reset clears the brand ConfigMap via the caller's token without deleting it. No update is sent
	// when the ConfigMap is already empty.
	Reset(ctx context.Context, ifMatch string) (*StoredBranding, error)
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
}

var _ BrandingSettingsStore = (*ConfigMapBrandingSettingsStore)(nil)

func newBrandingSettingsStore(sa kubernetes.Interface, caller CallerClientsFunc, namespace string) *ConfigMapBrandingSettingsStore {
	return &ConfigMapBrandingSettingsStore{sa: sa, caller: caller, namespace: namespace, now: time.Now,
		versionOf: configMapMetadataVersion}
}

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
func (s *ConfigMapBrandingSettingsStore) Version(ctx context.Context) (string, error) {
	if s.sa == nil {
		return "", fmt.Errorf("service account clientset not available")
	}
	return s.versionOf(ctx, s.sa, s.namespace, branding.ConfigMapName)
}

// Get implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Get(ctx context.Context) (*StoredBranding, error) {
	cm, err := s.read(ctx)
	if err != nil || cm == nil {
		return nil, err
	}
	return storedBranding(cm), nil
}

// Save implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Save(ctx context.Context, content BrandingContent, ifMatch string) (*StoredBranding, error) {
	return s.write(ctx, ifMatch, func(cm *corev1.ConfigMap) bool {
		s.fill(cm, content)
		return true
	})
}

// Reset implements BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Reset(ctx context.Context, ifMatch string) (*StoredBranding, error) {
	return s.write(ctx, ifMatch, func(cm *corev1.ConfigMap) bool {
		if len(cm.Data) == 0 && len(cm.BinaryData) == 0 {
			return false
		}
		cm.Data, cm.BinaryData = nil, nil
		s.stamp(cm)
		return true
	})
}

// write loads the live ConfigMap with the service account, validates preconditions, invokes change on a
// copy, then patches via the caller's token. change returning false means the write is skipped.
func (s *ConfigMapBrandingSettingsStore) write(ctx context.Context, ifMatch string, change func(*corev1.ConfigMap) bool) (*StoredBranding, error) {
	current, err := s.read(ctx)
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
	return storedBranding(saved), nil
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

func (s *ConfigMapBrandingSettingsStore) read(ctx context.Context) (*corev1.ConfigMap, error) {
	if s.sa == nil {
		return nil, fmt.Errorf("service account clientset not available")
	}
	name := branding.ConfigMapName
	cm, err := s.sa.CoreV1().ConfigMaps(s.namespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ConfigMap %s: %w", name, err)
	}
	return cm, nil
}

// checkBrandingWrite applies optimistic locking: If-Match must match current.ResourceVersion.
func checkBrandingWrite(current *corev1.ConfigMap, ifMatch string) error {
	switch {
	case ifMatch == "":
		return ErrBrandingIfMatchRequired
	case ifMatch != current.ResourceVersion:
		return ErrBrandingStale
	}
	return nil
}

// fill replaces cm data from content, restricted to branding keys. Existing labels and non-brand
// annotations remain.
func (s *ConfigMapBrandingSettingsStore) fill(cm *corev1.ConfigMap, content BrandingContent) {
	cm.Data, cm.BinaryData = content.ConfigMapData()
	s.stamp(cm)
}

// ConfigMapData is content as the brand ConfigMap holds it: the names and About text under data
// (optional ones left out when empty), every file under binaryData.
func (c BrandingContent) ConfigMapData() (map[string]string, map[string][]byte) {
	data := map[string]string{branding.KeyProductName: c.ProductName}
	if c.PortalName != "" {
		data[branding.KeyPortalName] = c.PortalName
	}
	if c.AboutText != "" {
		data[branding.KeyAboutText] = c.AboutText
	}
	return data, maps.Clone(c.Files)
}

func (s *ConfigMapBrandingSettingsStore) stamp(cm *corev1.ConfigMap) {
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[BrandingChangedAtAnnotation] = s.now().UTC().Format(time.RFC3339)
}

func storedBranding(cm *corev1.ConfigMap) *StoredBranding {
	return &StoredBranding{
		BrandingContent: BrandingContent{
			ProductName: cm.Data[branding.KeyProductName],
			PortalName:  cm.Data[branding.KeyPortalName],
			AboutText:   cm.Data[branding.KeyAboutText],
			Files:       storedBrandingFiles(cm),
		},
		Data:            cm.Data,
		BinaryData:      cm.BinaryData,
		ChangedAt:       cm.Annotations[BrandingChangedAtAnnotation],
		ResourceVersion: cm.ResourceVersion,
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
