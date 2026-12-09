package repositories

// RHAISTRAT-3163 POC: exercises the ConfigMap-backed brand settings repository.

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const brandingTestNS = "dashboard-ns"

var brandCM = branding.ConfigMapName

// newVersionedClientset augments the fake clientset: on every ConfigMap create or update it assigns
// a new resourceVersion, approximating a real API server instead of the default fake tracker.
func newVersionedClientset(objects ...runtime.Object) *fake.Clientset {
	cs := fake.NewSimpleClientset(objects...)
	var rv atomic.Int64
	rv.Store(100)
	bump := func(a k8stesting.Action) (bool, runtime.Object, error) {
		obj, ok := a.(interface{ GetObject() runtime.Object })
		if !ok {
			return false, nil, nil
		}
		if cm, ok := obj.GetObject().(*corev1.ConfigMap); ok {
			cm.ResourceVersion = strconv.FormatInt(rv.Add(1), 10)
		}
		return false, nil, nil
	}
	cs.PrependReactor("create", "configmaps", bump)
	cs.PrependReactor("update", "configmaps", bump)
	return cs
}

// saView models what the service account sees in cluster: ConfigMap reads delegate to cluster; any
// other verb fails the test, since the SA must not mutate brand data.
func saView(t *testing.T, cluster *fake.Clientset) *fake.Clientset {
	t.Helper()
	sa := fake.NewSimpleClientset()
	sa.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if get, ok := a.(k8stesting.GetAction); ok && a.GetResource().Resource == "configmaps" {
			obj, err := cluster.Tracker().Get(a.GetResource(), get.GetNamespace(), get.GetName())
			return true, obj, err
		}
		t.Errorf("service-account client used for %s %s", a.GetVerb(), a.GetResource().Resource)
		return true, nil, errors.New("service account must not be used for this")
	})
	return sa
}

// newTestBrandingStore wires reads through the SA client.
func newTestBrandingStore(t *testing.T, cluster *fake.Clientset) *ConfigMapBrandingSettingsStore {
	t.Helper()
	s := newBrandingSettingsStore(saView(t, cluster), brandingTestNS)
	// Simple fakes lack a REST transport, so version lookup uses Get instead of metadata-only fetch.
	// The lighter metadata path is validated with envtest in the api package.
	s.versionOf = func(ctx context.Context, cs kubernetes.Interface, ns, name string) (string, error) {
		cm, err := cs.CoreV1().ConfigMaps(ns).Get(ctx, name, metav1.GetOptions{})
		if k8serrors.IsNotFound(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return cm.ResourceVersion, nil
	}
	return s
}

func brandConfigMap(rv string, annotations map[string]string, binary map[string][]byte) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: brandCM, Namespace: brandingTestNS,
			ResourceVersion: rv, Annotations: annotations,
			Labels: map[string]string{"example.com/team": "kept"},
		},
		Data:       map[string]string{branding.KeyProductName: "Old Name", "unknown": "dropped"},
		BinaryData: binary,
	}
}

func TestBrandingStore_Absent(t *testing.T) {
	store := newTestBrandingStore(t, newVersionedClientset())
	stored, err := store.Get(context.Background())
	require.NoError(t, err)
	assert.Nil(t, stored)
	assert.True(t, stored.Empty())
	version, err := store.Version(context.Background())
	require.NoError(t, err)
	assert.Empty(t, version)
}

func TestBrandingStore_GetAndVersion(t *testing.T) {
	cm := brandConfigMap("7", map[string]string{BrandingChangedAtAnnotation: "2026-12-04T10:30:00Z"},
		map[string][]byte{"logo-light.svg": []byte("<svg/>")})
	store := newTestBrandingStore(t, newVersionedClientset(cm))

	var asked struct{ ns, name string }
	versionOf := store.versionOf
	store.versionOf = func(ctx context.Context, cs kubernetes.Interface, ns, name string) (string, error) {
		asked.ns, asked.name = ns, name
		return versionOf(ctx, cs, ns, name)
	}
	version, err := store.Version(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "7", version)
	assert.Equal(t, brandingTestNS, asked.ns)
	assert.Equal(t, "dashboard-brand-default", asked.name)

	stored, err := store.Get(context.Background())
	require.NoError(t, err)
	assert.False(t, stored.Empty())
	assert.Equal(t, "Old Name", stored.ProductName)
	assert.Equal(t, cm.Data, stored.Data, "the raw maps are kept for ParseStored")
	assert.Equal(t, cm.BinaryData, stored.BinaryData)
	assert.Equal(t, map[string][]byte{"logo-light.svg": []byte("<svg/>")}, stored.Files)
	assert.Equal(t, "2026-12-04T10:30:00Z", stored.ChangedAt)
	assert.Equal(t, "7", stored.ResourceVersion)
}

var pngFile = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0}

// fromFileBrand constructs a brand ConfigMap like oc create configmap --from-file:
// SVG (UTF-8) keys sit in data; PNG (binary) keys sit in binaryData.
func fromFileBrand(rv string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: brandCM, Namespace: brandingTestNS, ResourceVersion: rv},
		Data: map[string]string{
			branding.KeyProductName: "Acme",
			"logo-light.svg":        `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`,
		},
		BinaryData: map[string][]byte{"favicon.png": pngFile},
	}
}

func TestBrandingStore_GetReadsFilesFromData(t *testing.T) {
	cm := fromFileBrand("7")
	cm.Data["unknown.svg"] = "not a slot"
	stored, err := newTestBrandingStore(t, newVersionedClientset(cm)).Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{
		"logo-light.svg": []byte(cm.Data["logo-light.svg"]),
		"favicon.png":    cm.BinaryData["favicon.png"],
	}, stored.Files, "slot files come from data and binaryData; other data keys are not files")
}

func TestBrandingStore_GetPrefersBinaryDataForTheSameKey(t *testing.T) {
	cm := fromFileBrand("7")
	cm.BinaryData["logo-light.svg"] = []byte("binary")
	stored, err := newTestBrandingStore(t, newVersionedClientset(cm)).Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []byte("binary"), stored.Files["logo-light.svg"])
}
