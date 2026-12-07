package repositories

// RHAISTRAT-3163 POC: holds branding material that admins configure under Settings > Branding.
// A single ConfigMap in the dashboard component namespace holds what they submit; the dashboard
// maintains that object. The operator consumes it, re-validates, and materializes ConfigMaps bootstrapping
// frontends read; reconciliation results sit on dashboard-branding annotation keys, which Get surfaces
// as apply status.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	// BrandingSettingsConfigMapName names the settings ConfigMap administrators edit. By contract the
	// name and namespace are not overrideable by API callers.
	BrandingSettingsConfigMapName = "dashboard-branding-settings"
	// BrandingGeneratedConfigMapName is the dashboard ConfigMap the operator maintains, including
	// fields that track apply progress.
	BrandingGeneratedConfigMapName = "dashboard-branding"

	// Text values use data keys; file slots use binaryData with matching key names.
	BrandingKeyProductName = "productName"
	BrandingKeyPortalName  = "portalName"
	BrandingKeyAboutText   = "aboutText"

	// Annotations the core-bff layer sets on the settings ConfigMap.
	BrandingChangedByAnnotation = "dashboard.opendatahub.io/branding-changed-by"
	BrandingChangedAtAnnotation = "dashboard.opendatahub.io/branding-changed-at"
	// When BrandingManagedExternallyAnnotation is present, GitOps owns the object and core-bff blocks writes.
	BrandingManagedExternallyAnnotation = "dashboard.opendatahub.io/branding-managed-externally"

	// Annotations the operator places on the generated ConfigMap.
	BrandingSourceVersionAnnotation = "dashboard.opendatahub.io/branding-source-version"
	BrandingStatusAnnotation        = "dashboard.opendatahub.io/branding-status"
	BrandingStatusVersionAnnotation = "dashboard.opendatahub.io/branding-status-version"
	BrandingStatusMessageAnnotation = "dashboard.opendatahub.io/branding-status-message"

	brandingFieldManager = "odh-dashboard"
)

// Write failures from BrandingSettingsStore use these values; handlers typically respond with 409.
var (
	ErrBrandingManagedExternally = errors.New("the branding settings are managed outside the dashboard")
	ErrBrandingIfMatchRequired   = errors.New("an If-Match header is required when branding settings exist")
	ErrBrandingStale             = errors.New("the branding settings changed since they were read")
)

// BrandingContent captures what administrators submit—string branding fields plus per-slot file bytes
// (e.g. logo-light.svg).
type BrandingContent struct {
	ProductName string
	PortalName  string
	AboutText   string
	Files       map[string][]byte
}

// StoredBranding is a Get result with the settings ConfigMap parsed into fields.
type StoredBranding struct {
	BrandingContent
	ChangedBy         string
	ChangedAt         string
	ManagedExternally bool
	ResourceVersion   string
}

// BrandingSnapshot joins persisted settings (nil if absent) with operator-reported apply state.
type BrandingSnapshot struct {
	Settings *StoredBranding
	Status   models.BrandingStatus
}

// BrandingSettingsStore performs branding I/O against exactly the settings ConfigMap in the
// namespace supplied at construction time.
type BrandingSettingsStore interface {
	// Get loads persisted branding and the current apply status.
	Get(ctx context.Context) (*BrandingSnapshot, error)
	// Save persists content: creates when ifMatch is empty and nothing exists yet; otherwise updates with
	// ifMatch version checks and stamps changedBy and change time.
	Save(ctx context.Context, content BrandingContent, changedBy, ifMatch string) (*BrandingSnapshot, error)
	// Delete clears branding after ifMatch matches the live resourceVersion. Returns false when there was
	// nothing to remove.
	Delete(ctx context.Context, ifMatch string) (bool, error)
}

// ConfigMapBrandingSettingsStore backs BrandingSettingsStore with Kubernetes ConfigMaps.
// Client choice follows auth: on OpenShift, post-route admin login uses the dashboard service account;
// otherwise caller policy may route through the user token instead of the SA.
type ConfigMapBrandingSettingsStore struct {
	clients   clientSource
	namespace string
	now       func() time.Time
}

var _ BrandingSettingsStore = (*ConfigMapBrandingSettingsStore)(nil)

func newBrandingSettingsStore(clients clientSource, namespace string) *ConfigMapBrandingSettingsStore {
	return &ConfigMapBrandingSettingsStore{clients: clients, namespace: namespace, now: time.Now}
}

// Get satisfies BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Get(ctx context.Context) (*BrandingSnapshot, error) {
	cs, err := s.clients.typed(ctx)
	if err != nil {
		return nil, err
	}
	current, err := s.getConfigMap(ctx, cs, BrandingSettingsConfigMapName)
	if err != nil {
		return nil, err
	}
	return s.snapshot(ctx, cs, current)
}

// Save satisfies BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Save(ctx context.Context, content BrandingContent, changedBy, ifMatch string) (*BrandingSnapshot, error) {
	cs, err := s.clients.typed(ctx)
	if err != nil {
		return nil, err
	}
	current, err := s.getConfigMap(ctx, cs, BrandingSettingsConfigMapName)
	if err != nil {
		return nil, err
	}
	if err := checkBrandingWrite(current, ifMatch); err != nil {
		return nil, err
	}

	cms := cs.CoreV1().ConfigMaps(s.namespace)
	var saved *corev1.ConfigMap
	if current == nil {
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: BrandingSettingsConfigMapName, Namespace: s.namespace}}
		s.fill(cm, content, changedBy)
		saved, err = cms.Create(ctx, cm, metav1.CreateOptions{FieldManager: brandingFieldManager})
		if k8serrors.IsAlreadyExists(err) {
			return nil, ErrBrandingStale
		}
	} else {
		// DeepCopy preserves resourceVersion from the prior read (matching ifMatch); a concurrent update
		// causes the apiserver to reject with conflict.
		cm := current.DeepCopy()
		s.fill(cm, content, changedBy)
		saved, err = cms.Update(ctx, cm, metav1.UpdateOptions{FieldManager: brandingFieldManager})
		if k8serrors.IsConflict(err) || k8serrors.IsNotFound(err) {
			return nil, ErrBrandingStale
		}
	}
	if err != nil {
		return nil, err
	}
	return s.snapshot(ctx, cs, saved)
}

// Delete satisfies BrandingSettingsStore.
func (s *ConfigMapBrandingSettingsStore) Delete(ctx context.Context, ifMatch string) (bool, error) {
	cs, err := s.clients.typed(ctx)
	if err != nil {
		return false, err
	}
	current, err := s.getConfigMap(ctx, cs, BrandingSettingsConfigMapName)
	if err != nil || current == nil {
		// Missing ConfigMap implies defaults already apply.
		return false, err
	}
	if err := checkBrandingWrite(current, ifMatch); err != nil {
		return false, err
	}
	rv := current.ResourceVersion
	err = cs.CoreV1().ConfigMaps(s.namespace).Delete(ctx, BrandingSettingsConfigMapName,
		metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: &rv}})
	switch {
	case k8serrors.IsConflict(err):
		return false, ErrBrandingStale
	case k8serrors.IsNotFound(err):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// checkBrandingWrite blocks externally managed branding and enforces optimistic concurrency: existing
// settings require If-Match equal to resourceVersion; absent settings with a nonempty If-Match mean stale
// client state.
func checkBrandingWrite(current *corev1.ConfigMap, ifMatch string) error {
	switch {
	case current == nil && ifMatch != "":
		return ErrBrandingStale
	case current == nil:
		return nil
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

// fill overwrites cm from content, emitting only contract-defined keys so the operator never sees
// leftover slots. Labels and other annotations are preserved.
func (s *ConfigMapBrandingSettingsStore) fill(cm *corev1.ConfigMap, content BrandingContent, changedBy string) {
	cm.Data = map[string]string{BrandingKeyProductName: content.ProductName}
	if content.PortalName != "" {
		cm.Data[BrandingKeyPortalName] = content.PortalName
	}
	if content.AboutText != "" {
		cm.Data[BrandingKeyAboutText] = content.AboutText
	}
	cm.BinaryData = maps.Clone(content.Files)
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[BrandingChangedByAnnotation] = changedBy
	cm.Annotations[BrandingChangedAtAnnotation] = s.now().UTC().Format(time.RFC3339)
}

func (s *ConfigMapBrandingSettingsStore) getConfigMap(ctx context.Context, cs kubernetes.Interface, name string) (*corev1.ConfigMap, error) {
	cm, err := cs.CoreV1().ConfigMaps(s.namespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ConfigMap %s: %w", name, err)
	}
	return cm, nil
}

// snapshot assembles the API view from settings and apply status derived from operator annotations.
func (s *ConfigMapBrandingSettingsStore) snapshot(ctx context.Context, cs kubernetes.Interface, settings *corev1.ConfigMap) (*BrandingSnapshot, error) {
	if settings == nil {
		return &BrandingSnapshot{Status: DeriveBrandingStatus("", nil)}, nil
	}
	generated, err := s.getConfigMap(ctx, cs, BrandingGeneratedConfigMapName)
	if err != nil {
		return nil, err
	}
	stored := &StoredBranding{
		BrandingContent: BrandingContent{
			ProductName: settings.Data[BrandingKeyProductName],
			PortalName:  settings.Data[BrandingKeyPortalName],
			AboutText:   settings.Data[BrandingKeyAboutText],
			Files:       storedBrandingFiles(settings),
		},
		ChangedBy:         settings.Annotations[BrandingChangedByAnnotation],
		ChangedAt:         settings.Annotations[BrandingChangedAtAnnotation],
		ManagedExternally: isBrandingManagedExternally(settings),
		ResourceVersion:   settings.ResourceVersion,
	}
	var annotations map[string]string
	if generated != nil {
		annotations = generated.Annotations
	}
	return &BrandingSnapshot{Settings: stored, Status: DeriveBrandingStatus(settings.ResourceVersion, annotations)}, nil
}

// storedBrandingFiles collects file slots from the settings ConfigMap. UI saves land in binaryData, yet
// `oc create configmap --from-file` may store UTF-8 SVG under data; the operator honors either. Merging
// both on read means a subsequent save round-trips CLI-created entries: fill copies every file into
// binaryData unchanged and keeps only name keys in data, avoiding duplicate slot keys.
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

// DeriveBrandingStatus interprets operator annotations on the generated ConfigMap for the given
// settingsVersion (pass "" if settings are absent).
func DeriveBrandingStatus(settingsVersion string, generated map[string]string) models.BrandingStatus {
	switch {
	case settingsVersion == "":
		return models.BrandingStatus{State: models.BrandingStateNone}
	case generated[BrandingStatusVersionAnnotation] == settingsVersion && generated[BrandingStatusAnnotation] == models.BrandingStateInvalid:
		return models.BrandingStatus{State: models.BrandingStateInvalid, Message: generated[BrandingStatusMessageAnnotation]}
	case generated[BrandingStatusVersionAnnotation] == settingsVersion && generated[BrandingStatusAnnotation] == models.BrandingStateRestarting:
		// The operator wrote this version's files and waits for the UIs to roll out with them. A message
		// says that an apply failed and the operator retries it.
		return models.BrandingStatus{State: models.BrandingStateRestarting, Message: generated[BrandingStatusMessageAnnotation]}
	case generated[BrandingSourceVersionAnnotation] == settingsVersion:
		return models.BrandingStatus{State: models.BrandingStateApplied}
	default:
		return models.BrandingStatus{State: models.BrandingStatePending}
	}
}

// ContentSHA256 hashes branding for logging without exposing bytes. Identical payloads yield identical
// digests; nil receivers add no material.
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
		field('d', BrandingKeyProductName, []byte(c.ProductName))
		field('d', BrandingKeyPortalName, []byte(c.PortalName))
		field('d', BrandingKeyAboutText, []byte(c.AboutText))
		for _, key := range slices.Sorted(maps.Keys(c.Files)) {
			field('f', key, c.Files[key])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
