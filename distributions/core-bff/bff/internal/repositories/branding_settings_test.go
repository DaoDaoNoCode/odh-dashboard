package repositories

// RHAISTRAT-3163 POC: coverage of the branding settings repository.

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const brandingTestNS = "dashboard-ns"

// newVersionedClientset wraps the fake clientset so each ConfigMap create or update gets
// a fresh resourceVersion, mirroring the API server rather than the stock fake tracker.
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

func newTestBrandingStore(cs kubernetes.Interface) *ConfigMapBrandingSettingsStore {
	s := newBrandingSettingsStore(saSource(cs, nil), brandingTestNS)
	s.now = func() time.Time { return time.Date(2026, 12, 4, 11, 30, 0, 0, time.FixedZone("CET", 3600)) }
	return s
}

func settingsConfigMap(rv string, annotations map[string]string, binary map[string][]byte) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: BrandingSettingsConfigMapName, Namespace: brandingTestNS,
			ResourceVersion: rv, Annotations: annotations,
			Labels: map[string]string{"app": "kept"},
		},
		Data:       map[string]string{BrandingKeyProductName: "Old Name", "unknown": "dropped"},
		BinaryData: binary,
	}
}

func configMapWrites(cs *fake.Clientset) []k8stesting.Action {
	var out []k8stesting.Action
	for _, a := range cs.Actions() {
		if a.GetResource().Resource == "configmaps" && a.GetVerb() != "get" && a.GetVerb() != "list" && a.GetVerb() != "watch" {
			out = append(out, a)
		}
	}
	return out
}

func storedSettings(t *testing.T, cs kubernetes.Interface) *corev1.ConfigMap {
	t.Helper()
	cm, err := cs.CoreV1().ConfigMaps(brandingTestNS).Get(context.Background(), BrandingSettingsConfigMapName, metav1.GetOptions{})
	require.NoError(t, err)
	return cm
}

func TestBrandingStore_GetNone(t *testing.T) {
	snap, err := newTestBrandingStore(newVersionedClientset()).Get(context.Background())
	require.NoError(t, err)
	assert.Nil(t, snap.Settings)
	assert.Equal(t, models.BrandingStateNone, snap.Status.State)
}

func TestBrandingStore_Create(t *testing.T) {
	cs := newVersionedClientset()
	store := newTestBrandingStore(cs)

	snap, err := store.Save(context.Background(), BrandingContent{
		ProductName: "Acme AI Cloud",
		Files:       map[string][]byte{"logo-light.svg": []byte("<svg/>")},
	}, "admin-user", "")
	require.NoError(t, err)

	require.NotNil(t, snap.Settings)
	assert.Equal(t, "Acme AI Cloud", snap.Settings.ProductName)
	assert.NotEmpty(t, snap.Settings.ResourceVersion)
	assert.Equal(t, models.BrandingStatePending, snap.Status.State, "the operator has not seen it yet")

	cm := storedSettings(t, cs)
	assert.Equal(t, map[string]string{BrandingKeyProductName: "Acme AI Cloud"}, cm.Data, "empty optional values are not written")
	assert.Equal(t, []byte("<svg/>"), cm.BinaryData["logo-light.svg"])
	assert.Equal(t, "admin-user", cm.Annotations[BrandingChangedByAnnotation])
	assert.Equal(t, "2026-12-04T10:30:00Z", cm.Annotations[BrandingChangedAtAnnotation], "RFC 3339 in UTC")

	writes := configMapWrites(cs)
	require.Len(t, writes, 1)
	create := writes[0].(k8stesting.CreateActionImpl)
	assert.Equal(t, "create", create.GetVerb())
	assert.Equal(t, "odh-dashboard", create.CreateOptions.FieldManager)
}

func TestBrandingStore_CreateWhenAppearedMeanwhileIsStale(t *testing.T) {
	cs := newVersionedClientset()
	cs.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewAlreadyExists(corev1.Resource("configmaps"), BrandingSettingsConfigMapName)
	})
	_, err := newTestBrandingStore(cs).Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "")
	assert.ErrorIs(t, err, ErrBrandingStale)
}

func TestBrandingStore_UpdateWithMatchingVersion(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", map[string]string{"keep": "me"}, map[string][]byte{"logo-light.svg": []byte("old")}))
	store := newTestBrandingStore(cs)

	snap, err := store.Save(context.Background(), BrandingContent{
		ProductName: "Acme",
		PortalName:  "Acme Portal",
		AboutText:   "About Acme",
		Files:       map[string][]byte{"logo-light.png": []byte("png")},
	}, "admin-user", "7")
	require.NoError(t, err)
	assert.NotEqual(t, "7", snap.Settings.ResourceVersion)

	cm := storedSettings(t, cs)
	assert.Equal(t, map[string]string{
		BrandingKeyProductName: "Acme", BrandingKeyPortalName: "Acme Portal", BrandingKeyAboutText: "About Acme",
	}, cm.Data, "only contract keys remain")
	assert.Equal(t, map[string][]byte{"logo-light.png": []byte("png")}, cm.BinaryData,
		"the stored file set is the saved one: the old logo-light.svg key is gone")
	assert.Equal(t, "me", cm.Annotations["keep"], "other annotations are kept")
	assert.Equal(t, "kept", cm.Labels["app"])

	writes := configMapWrites(cs)
	require.Len(t, writes, 1, "one ConfigMap write per save")
	update := writes[0].(k8stesting.UpdateActionImpl)
	assert.Equal(t, "odh-dashboard", update.UpdateOptions.FieldManager)
}

func TestBrandingStore_UpdateSendsTheReadVersion(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", nil, nil))
	var sent string
	cs.PrependReactor("update", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		sent = a.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap).ResourceVersion
		return false, nil, nil
	})
	_, err := newTestBrandingStore(cs).Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Equal(t, "7", sent, "the API server checks the update against the version the client read")
}

func TestBrandingStore_StaleVersionIsConflict(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", nil, nil))
	store := newTestBrandingStore(cs)

	_, err := store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "6")
	assert.ErrorIs(t, err, ErrBrandingStale)
	_, err = store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "")
	assert.ErrorIs(t, err, ErrBrandingIfMatchRequired)
	assert.Empty(t, configMapWrites(cs), "nothing is written on a refused save")

	// When the object changes after the read but before the write, the API server rejects the update.
	cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewConflict(corev1.Resource("configmaps"), BrandingSettingsConfigMapName, errors.New("changed"))
	})
	_, err = store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingStale)
}

func TestBrandingStore_IfMatchWithoutSettingsIsStale(t *testing.T) {
	cs := newVersionedClientset()
	_, err := newTestBrandingStore(cs).Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingStale, "the client saw settings that were deleted since")
	assert.Empty(t, configMapWrites(cs))
}

func TestBrandingStore_ManagedExternallyIsRefused(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", map[string]string{BrandingManagedExternallyAnnotation: "true"}, nil))
	store := newTestBrandingStore(cs)

	snap, err := store.Get(context.Background())
	require.NoError(t, err)
	assert.True(t, snap.Settings.ManagedExternally)

	_, err = store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingManagedExternally)
	_, err = store.Delete(context.Background(), "7")
	assert.ErrorIs(t, err, ErrBrandingManagedExternally)
	assert.Empty(t, configMapWrites(cs))
}

func TestBrandingStore_DeleteWithPrecondition(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", nil, nil))
	store := newTestBrandingStore(cs)

	_, err := store.Delete(context.Background(), "6")
	assert.ErrorIs(t, err, ErrBrandingStale)
	_, err = store.Delete(context.Background(), "")
	assert.ErrorIs(t, err, ErrBrandingIfMatchRequired)
	assert.Empty(t, configMapWrites(cs))

	deleted, err := store.Delete(context.Background(), "7")
	require.NoError(t, err)
	assert.True(t, deleted)
	writes := configMapWrites(cs)
	require.Len(t, writes, 1)
	del := writes[0].(k8stesting.DeleteActionImpl)
	require.NotNil(t, del.DeleteOptions.Preconditions)
	require.NotNil(t, del.DeleteOptions.Preconditions.ResourceVersion)
	assert.Equal(t, "7", *del.DeleteOptions.Preconditions.ResourceVersion)

	_, err = cs.CoreV1().ConfigMaps(brandingTestNS).Get(context.Background(), BrandingSettingsConfigMapName, metav1.GetOptions{})
	assert.True(t, k8serrors.IsNotFound(err))

	deleted, err = store.Delete(context.Background(), "7")
	require.NoError(t, err, "nothing stored: already the defaults")
	assert.False(t, deleted)
}

func TestBrandingStore_DeleteRefusedByPreconditionIsStale(t *testing.T) {
	cs := newVersionedClientset(settingsConfigMap("7", nil, nil))
	cs.PrependReactor("delete", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewConflict(corev1.Resource("configmaps"), BrandingSettingsConfigMapName, errors.New("precondition failed"))
	})
	_, err := newTestBrandingStore(cs).Delete(context.Background(), "7")
	assert.ErrorIs(t, err, ErrBrandingStale)
}

// With caller credential policy, the store operates only on the caller's client; if that
// client cannot be obtained, operations error out and the service-account clientset stays idle.
func TestBrandingStore_CallerPolicyNeverUsesServiceAccount(t *testing.T) {
	sa := fake.NewSimpleClientset()
	sa.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		t.Errorf("service-account client used: %s %s", a.GetVerb(), a.GetResource().Resource)
		return true, nil, errors.New("service account must not be used")
	})
	callerErr := errors.New("no caller token")
	clients := newClientSource(RepositoriesConfig{
		CredentialPolicy: CredentialPolicyCaller,
		SAClientset:      sa,
		CallerClients: func(context.Context) (kubernetes.Interface, dynamic.Interface, error) {
			return nil, nil, callerErr
		},
	})
	store := newBrandingSettingsStore(clients, brandingTestNS)

	_, err := store.Get(context.Background())
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)
	assert.ErrorIs(t, err, callerErr)
	_, err = store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "")
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)
	_, err = store.Delete(context.Background(), "1")
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)
	assert.Empty(t, sa.Actions())
}

func TestBrandingStore_CallerPolicyUsesCallerClients(t *testing.T) {
	sa := fake.NewSimpleClientset()
	sa.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		t.Errorf("service-account client used: %s %s", a.GetVerb(), a.GetResource().Resource)
		return true, nil, errors.New("service account must not be used")
	})
	caller := newVersionedClientset()
	store := newBrandingSettingsStore(newClientSource(RepositoriesConfig{
		CredentialPolicy: CredentialPolicyCaller,
		SAClientset:      sa,
		CallerClients: func(context.Context) (kubernetes.Interface, dynamic.Interface, error) {
			return caller, nil, nil
		},
	}), brandingTestNS)

	_, err := store.Save(context.Background(), BrandingContent{ProductName: "Acme"}, "admin", "")
	require.NoError(t, err)
	assert.Len(t, configMapWrites(caller), 1)
}

func TestDeriveBrandingStatus(t *testing.T) {
	gen := func(source, status, statusVersion, msg string) map[string]string {
		return map[string]string{
			BrandingSourceVersionAnnotation: source,
			BrandingStatusAnnotation:        status,
			BrandingStatusVersionAnnotation: statusVersion,
			BrandingStatusMessageAnnotation: msg,
		}
	}
	for _, tc := range []struct {
		name      string
		version   string
		generated map[string]string
		want      models.BrandingStatus
	}{
		{"no settings", "", gen("5", "Applied", "5", ""), models.BrandingStatus{State: "None"}},
		{"no generated ConfigMap", "7", nil, models.BrandingStatus{State: "Pending"}},
		{"applied this version", "7", gen("7", "Applied", "7", ""), models.BrandingStatus{State: "Applied"}},
		{"older version applied", "7", gen("5", "Applied", "5", ""), models.BrandingStatus{State: "Pending"}},
		{"this version refused", "7", gen("5", "Invalid", "7", "logo-light.svg is not an accepted SVG"),
			models.BrandingStatus{State: "Invalid", Message: "logo-light.svg is not an accepted SVG"}},
		{"an older version was refused", "7", gen("5", "Invalid", "6", "old"), models.BrandingStatus{State: "Pending"}},
		{"this version restarting", "7", gen("5", "Restarting", "7", ""), models.BrandingStatus{State: "Restarting"}},
		{"this version restarting after a failed apply", "7", gen("5", "Restarting", "7", "Applying the brand failed; the dashboard operator retries: x"),
			models.BrandingStatus{State: "Restarting", Message: "Applying the brand failed; the dashboard operator retries: x"}},
		{"an older version restarting", "7", gen("5", "Restarting", "6", ""), models.BrandingStatus{State: "Pending"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, DeriveBrandingStatus(tc.version, tc.generated))
		})
	}
}

func TestBrandingStore_GetReportsStatusFromGeneratedConfigMap(t *testing.T) {
	generated := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: BrandingGeneratedConfigMapName, Namespace: brandingTestNS,
		Annotations: map[string]string{BrandingSourceVersionAnnotation: "7"},
	}}
	cs := newVersionedClientset(settingsConfigMap("7", nil, nil), generated)
	snap, err := newTestBrandingStore(cs).Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, models.BrandingStateApplied, snap.Status.State)
}

func TestContentSHA256(t *testing.T) {
	a := &BrandingContent{ProductName: "Acme", Files: map[string][]byte{"favicon.svg": []byte("x"), "logo-light.svg": []byte("y")}}
	b := &BrandingContent{ProductName: "Acme", Files: map[string][]byte{"logo-light.svg": []byte("y"), "favicon.svg": []byte("x")}}
	assert.Equal(t, a.ContentSHA256(), b.ContentSHA256(), "independent of map order")
	assert.Len(t, a.ContentSHA256(), 64)

	c := &BrandingContent{ProductName: "Acmefavicon.svg", Files: map[string][]byte{"logo-light.svg": []byte("y")}}
	assert.NotEqual(t, a.ContentSHA256(), c.ContentSHA256(), "fields are length-delimited")
	var none *BrandingContent
	assert.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", none.ContentSHA256(),
		"no brand digests as empty input, the SHA-256 of nothing")
	assert.NotEqual(t, none.ContentSHA256(), (&BrandingContent{}).ContentSHA256())
}

// fromFileSettings builds the settings ConfigMap the way `oc create configmap --from-file` does:
// valid UTF-8 files (SVG) land under data, binary files (PNG) under binaryData.
func fromFileSettings(rv string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: BrandingSettingsConfigMapName, Namespace: brandingTestNS, ResourceVersion: rv},
		Data: map[string]string{
			BrandingKeyProductName: "Acme",
			"logo-light.svg":       `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`,
		},
		BinaryData: map[string][]byte{"favicon.png": {0x89, 'P', 'N', 'G'}},
	}
}

// assertOperatorShape checks the parse rules of the operator (parseBrandingSettings) on a saved
// settings ConfigMap: only name keys in data, every other key is a slot file, one file per slot,
// and no key in both maps.
func assertOperatorShape(t *testing.T, cm *corev1.ConfigMap) {
	t.Helper()
	names := map[string]bool{BrandingKeyProductName: true, BrandingKeyPortalName: true, BrandingKeyAboutText: true}
	assert.Contains(t, cm.Data, BrandingKeyProductName)
	for key := range cm.Data {
		assert.True(t, names[key], "data holds only name keys, found %q", key)
	}
	slots := map[string]string{}
	for key := range cm.BinaryData {
		assert.False(t, names[key], "name key %q must not be in binaryData", key)
		slot, ok := branding.SlotForKey(key)
		if !assert.True(t, ok, "unknown binaryData key %q", key) {
			continue
		}
		if prev, taken := slots[slot.FormName]; taken {
			assert.Failf(t, "two files for one slot", "%q and %q", prev, key)
		}
		slots[slot.FormName] = key
	}
}

func TestBrandingStore_GetReadsFilesFromData(t *testing.T) {
	cm := fromFileSettings("7")
	cm.Data["unknown.svg"] = "not a slot"
	snap, err := newTestBrandingStore(newVersionedClientset(cm)).Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{
		"logo-light.svg": []byte(cm.Data["logo-light.svg"]),
		"favicon.png":    cm.BinaryData["favicon.png"],
	}, snap.Settings.Files, "slot files come from data and binaryData; other data keys are not files")
}

func TestBrandingStore_GetPrefersBinaryDataForTheSameKey(t *testing.T) {
	cm := fromFileSettings("7")
	cm.BinaryData["logo-light.svg"] = []byte("binary")
	snap, err := newTestBrandingStore(newVersionedClientset(cm)).Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []byte("binary"), snap.Settings.Files["logo-light.svg"])
}

func TestBrandingStore_SaveKeepsFilesFromDataInBinaryData(t *testing.T) {
	cs := newVersionedClientset(fromFileSettings("7"))
	store := newTestBrandingStore(cs)
	before, err := store.Get(context.Background())
	require.NoError(t, err)

	content := before.Settings.BrandingContent
	content.AboutText = "About Acme"
	_, err = store.Save(context.Background(), content, "admin-user", "7")
	require.NoError(t, err)

	cm := storedSettings(t, cs)
	assert.Equal(t, map[string]string{BrandingKeyProductName: "Acme", BrandingKeyAboutText: "About Acme"}, cm.Data)
	assert.Equal(t, map[string][]byte{
		"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`),
		"favicon.png":    {0x89, 'P', 'N', 'G'},
	}, cm.BinaryData, "the SVG moves from data to binaryData with the same bytes")
	assertOperatorShape(t, cm)
}
