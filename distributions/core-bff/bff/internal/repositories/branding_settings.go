package repositories

// RHAISTRAT-3163 POC: branding an administrator configures via Settings > Branding. One ConfigMap,
// dashboard-brand-default, lives in the applications namespace. The dashboard operator provisions it empty and does not mutate its data.
// core-bff loads it via its service account.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	// BrandingChangedAtAnnotation is the annotation core-bff sets to the time of each save or reset.
	BrandingChangedAtAnnotation = "dashboard.opendatahub.io/branding-changed-at"

	// partialMetadataAccept tells the API server to return metadata for the object, not the full body.
	partialMetadataAccept = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1,application/json"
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

// BrandingSettingsStore loads the brand ConfigMap.
type BrandingSettingsStore interface {
	// Version fetches resourceVersion from a metadata-only GET using the service account, or ""
	// if the ConfigMap is missing.
	Version(ctx context.Context) (string, error)
	// Get loads the brand ConfigMap with the service account; returns nil when absent.
	Get(ctx context.Context) (*StoredBranding, error)
}

// ConfigMapBrandingSettingsStore implements BrandingSettingsStore against ConfigMaps.
type ConfigMapBrandingSettingsStore struct {
	// sa makes every read.
	sa        kubernetes.Interface
	namespace string
	// versionOf looks up a ConfigMap's resourceVersion, or "" if missing. Swappable in tests because
	// fake clientsets lack a REST client.
	versionOf func(ctx context.Context, cs kubernetes.Interface, namespace, name string) (string, error)
}

var _ BrandingSettingsStore = (*ConfigMapBrandingSettingsStore)(nil)

func newBrandingSettingsStore(sa kubernetes.Interface, namespace string) *ConfigMapBrandingSettingsStore {
	return &ConfigMapBrandingSettingsStore{sa: sa, namespace: namespace, versionOf: configMapMetadataVersion}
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
