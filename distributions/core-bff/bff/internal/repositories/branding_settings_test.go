package repositories

// RHAISTRAT-3163 POC: exercises the ConfigMap-backed brand settings repository.

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	authnv1 "k8s.io/api/authentication/v1"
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

var brandCM = branding.ConfigMapName(branding.DefaultBrand)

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

// newTestBrandingStore wires reads through the SA client and writes through the caller client.
func newTestBrandingStore(t *testing.T, cluster *fake.Clientset) *ConfigMapBrandingSettingsStore {
	t.Helper()
	s := newBrandingSettingsStore(saView(t, cluster), callerOf(cluster), brandingTestNS, true)
	s.now = func() time.Time { return time.Date(2026, 12, 4, 11, 30, 0, 0, time.FixedZone("CET", 3600)) }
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

func callerOf(cs kubernetes.Interface) CallerClientsFunc {
	return func(context.Context) (kubernetes.Interface, dynamic.Interface, error) { return cs, nil, nil }
}

func brandConfigMap(rv string, annotations map[string]string, binary map[string][]byte) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: brandCM, Namespace: brandingTestNS,
			ResourceVersion: rv, Annotations: annotations,
			Labels: map[string]string{branding.BrandLabel: branding.DefaultBrand},
		},
		Data:       map[string]string{branding.KeyProductName: "Old Name", "unknown": "dropped"},
		BinaryData: binary,
	}
}

func emptyBrandConfigMap(rv string) *corev1.ConfigMap {
	cm := brandConfigMap(rv, nil, nil)
	cm.Data = nil
	return cm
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

func storedBrand(t *testing.T, cs kubernetes.Interface) *corev1.ConfigMap {
	t.Helper()
	cm, err := cs.CoreV1().ConfigMaps(brandingTestNS).Get(context.Background(), brandCM, metav1.GetOptions{})
	require.NoError(t, err)
	return cm
}

func TestBrandingStore_Absent(t *testing.T) {
	store := newTestBrandingStore(t, newVersionedClientset())
	stored, err := store.Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.Nil(t, stored)
	assert.True(t, stored.Empty())
	version, err := store.Version(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.Empty(t, version)
}

func TestBrandingStore_GetAndVersion(t *testing.T) {
	cm := brandConfigMap("7", map[string]string{BrandingChangedByAnnotation: "admin-user", BrandingChangedAtAnnotation: "2026-12-04T10:30:00Z"},
		map[string][]byte{"logo-light.svg": []byte("<svg/>")})
	store := newTestBrandingStore(t, newVersionedClientset(cm))

	var asked struct{ ns, name string }
	versionOf := store.versionOf
	store.versionOf = func(ctx context.Context, cs kubernetes.Interface, ns, name string) (string, error) {
		asked.ns, asked.name = ns, name
		return versionOf(ctx, cs, ns, name)
	}
	version, err := store.Version(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.Equal(t, "7", version)
	assert.Equal(t, brandingTestNS, asked.ns)
	assert.Equal(t, "dashboard-brand-default", asked.name)

	stored, err := store.Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.False(t, stored.Empty())
	assert.Equal(t, "Old Name", stored.ProductName)
	assert.Equal(t, cm.Data, stored.Data, "the raw maps are kept for ParseStored")
	assert.Equal(t, cm.BinaryData, stored.BinaryData)
	assert.Equal(t, map[string][]byte{"logo-light.svg": []byte("<svg/>")}, stored.Files)
	assert.Equal(t, "admin-user", stored.ChangedBy)
	assert.Equal(t, "2026-12-04T10:30:00Z", stored.ChangedAt)
	assert.Equal(t, "7", stored.ResourceVersion)
	assert.False(t, stored.ManagedExternally)
}

func TestBrandingStore_SaveNeedsTheOperatorsConfigMap(t *testing.T) {
	cs := newVersionedClientset()
	store := newTestBrandingStore(t, cs)
	_, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "")
	assert.ErrorIs(t, err, ErrBrandingNotSetUp)
	_, err = store.Reset(context.Background(), branding.DefaultBrand, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingNotSetUp)
	assert.Empty(t, configMapWrites(cs), "core-bff never creates the brand ConfigMap")
}

func TestBrandingStore_SaveWithMatchingVersion(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", map[string]string{"keep": "me"}, map[string][]byte{"logo-light.svg": []byte("old")}))
	store := newTestBrandingStore(t, cs)

	saved, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{
		ProductName: "Acme",
		PortalName:  "Acme Portal",
		AboutText:   "About Acme",
		Files:       map[string][]byte{"logo-light.png": []byte("png")},
	}, "admin-user", "7")
	require.NoError(t, err)
	assert.NotEqual(t, "7", saved.ResourceVersion)
	assert.Equal(t, "Acme", saved.Data[branding.KeyProductName], "the result is the written ConfigMap")

	cm := storedBrand(t, cs)
	assert.Equal(t, map[string]string{
		branding.KeyProductName: "Acme", branding.KeyPortalName: "Acme Portal", branding.KeyAboutText: "About Acme",
	}, cm.Data, "only brand keys remain")
	assert.Equal(t, map[string][]byte{"logo-light.png": []byte("png")}, cm.BinaryData,
		"the stored file set is the saved one: the old logo-light.svg key is gone")
	assert.Equal(t, "me", cm.Annotations["keep"], "other annotations are kept")
	assert.Equal(t, "admin-user", cm.Annotations[BrandingChangedByAnnotation])
	assert.Equal(t, "2026-12-04T10:30:00Z", cm.Annotations[BrandingChangedAtAnnotation], "RFC 3339 in UTC")
	assert.Equal(t, "1", cm.Annotations[BrandingRevisionAnnotation], "the first save through the API")
	assert.Equal(t, int64(1), saved.Revision)
	assert.Equal(t, branding.DefaultBrand, cm.Labels[branding.BrandLabel], "the operator's marker label is kept")

	writes := configMapWrites(cs)
	require.Len(t, writes, 1, "one ConfigMap write per save")
	update := writes[0].(k8stesting.UpdateActionImpl)
	assert.Equal(t, "odh-dashboard", update.UpdateOptions.FieldManager)
}

// Every write through the API raises the revision by one from the stored one; a missing or
// malformed annotation counts as 0.
func TestBrandingStore_RevisionCountsWrites(t *testing.T) {
	for _, tc := range []struct{ stored, want string }{
		{"", "1"}, {"4", "5"}, {"not a number", "1"}, {"-3", "1"},
	} {
		annotations := map[string]string{}
		if tc.stored != "" {
			annotations[BrandingRevisionAnnotation] = tc.stored
		}
		cs := newVersionedClientset(brandConfigMap("7", annotations, nil))
		saved, err := newTestBrandingStore(t, cs).Save(context.Background(), branding.DefaultBrand,
			BrandingContent{ProductName: "Acme"}, "admin", "7")
		require.NoError(t, err, tc.stored)
		assert.Equal(t, tc.want, storedBrand(t, cs).Annotations[BrandingRevisionAnnotation], tc.stored)

		got, err := newTestBrandingStore(t, cs).Get(context.Background(), branding.DefaultBrand)
		require.NoError(t, err)
		assert.Equal(t, saved.Revision, got.Revision, tc.stored)
	}
}

func TestBrandingStore_SaveOmitsEmptyOptionalText(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	_, err := newTestBrandingStore(t, cs).Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{branding.KeyProductName: "Acme"}, storedBrand(t, cs).Data)
}

func TestBrandingStore_UpdateSendsTheReadVersion(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	var sent string
	cs.PrependReactor("update", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		sent = a.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap).ResourceVersion
		return false, nil, nil
	})
	_, err := newTestBrandingStore(t, cs).Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Equal(t, "7", sent, "the API server checks the update against the version the client read")
}

func TestBrandingStore_StaleVersionIsConflict(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	store := newTestBrandingStore(t, cs)

	_, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "6")
	assert.ErrorIs(t, err, ErrBrandingStale)
	_, err = store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "")
	assert.ErrorIs(t, err, ErrBrandingIfMatchRequired)
	_, err = store.Reset(context.Background(), branding.DefaultBrand, "admin", "6")
	assert.ErrorIs(t, err, ErrBrandingStale)
	assert.Empty(t, configMapWrites(cs), "nothing is written on a refused change")

	// If the resource changes between read and write, the apiserver returns conflict on update.
	cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewConflict(corev1.Resource("configmaps"), brandCM, errors.New("changed"))
	})
	_, err = store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingStale)
}

func TestBrandingStore_ManagedExternallyIsRefused(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", map[string]string{BrandingManagedExternallyAnnotation: "true"}, nil))
	store := newTestBrandingStore(t, cs)

	stored, err := store.Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.True(t, stored.ManagedExternally)

	_, err = store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingManagedExternally)
	_, err = store.Reset(context.Background(), branding.DefaultBrand, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingManagedExternally)
	assert.Empty(t, configMapWrites(cs))
}

func TestBrandingStore_ForbiddenWriteNamesTheCaller(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(corev1.Resource("configmaps"), brandCM, errors.New("RBAC"))
	})
	store := newTestBrandingStore(t, cs)
	_, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingWriteForbidden)
	assert.True(t, k8serrors.IsForbidden(err), "the Kubernetes error stays inspectable")
	_, err = store.Reset(context.Background(), branding.DefaultBrand, "admin", "7")
	assert.ErrorIs(t, err, ErrBrandingWriteForbidden)
}

// Writes never use the service-account client; missing caller credentials produce an error.
func TestBrandingStore_WritesNeedTheCallersClients(t *testing.T) {
	cluster := newVersionedClientset(brandConfigMap("7", nil, nil))
	callerErr := errors.New("no caller token")
	store := newTestBrandingStore(t, cluster)
	store.caller = func(context.Context) (kubernetes.Interface, dynamic.Interface, error) { return nil, nil, callerErr }

	_, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)
	assert.ErrorIs(t, err, callerErr)
	_, err = store.Reset(context.Background(), branding.DefaultBrand, "admin", "7")
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)

	store.caller = nil
	_, err = store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	assert.ErrorIs(t, err, ErrCallerClientsUnavailable)
	assert.Empty(t, configMapWrites(cluster))
	assert.Equal(t, "Old Name", storedBrand(t, cluster).Data[branding.KeyProductName])
}

func TestBrandingStore_ResetEmptiesButKeepsTheConfigMap(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", map[string]string{"keep": "me"}, map[string][]byte{"logo-light.svg": []byte("<svg/>")}))
	store := newTestBrandingStore(t, cs)

	reset, err := store.Reset(context.Background(), branding.DefaultBrand, "admin-user", "7")
	require.NoError(t, err)
	assert.True(t, reset.Empty())
	assert.NotEqual(t, "7", reset.ResourceVersion)

	cm := storedBrand(t, cs)
	assert.Empty(t, cm.Data)
	assert.Empty(t, cm.BinaryData)
	assert.Equal(t, branding.DefaultBrand, cm.Labels[branding.BrandLabel])
	assert.Equal(t, "me", cm.Annotations["keep"])
	assert.Equal(t, "admin-user", cm.Annotations[BrandingChangedByAnnotation])
	assert.Equal(t, "1", cm.Annotations[BrandingRevisionAnnotation], "a reset is a revision too")
	writes := configMapWrites(cs)
	require.Len(t, writes, 1)
	assert.Equal(t, "update", writes[0].GetVerb(), "reset is an update, never a delete")

	again, err := store.Reset(context.Background(), branding.DefaultBrand, "admin-user", reset.ResourceVersion)
	require.NoError(t, err)
	assert.Equal(t, reset.ResourceVersion, again.ResourceVersion)
	assert.Len(t, configMapWrites(cs), 1, "an empty brand is not written again")
}

// answerSelfReview makes cs answer a SelfSubjectReview with username.
func answerSelfReview(cs *fake.Clientset, username string) {
	cs.PrependReactor("create", "selfsubjectreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authnv1.SelfSubjectReview{Status: authnv1.SelfSubjectReviewStatus{
			UserInfo: authnv1.UserInfo{Username: username, Groups: []string{"system:authenticated"}},
		}}, nil
	})
}

func selfReviews(cs *fake.Clientset) int {
	n := 0
	for _, a := range cs.Actions() {
		if a.GetVerb() == "create" && a.GetResource().Resource == "selfsubjectreviews" {
			n++
		}
	}
	return n
}

// The write identity comes from a SelfSubjectReview on the client that made the update, never
// from the service account (saView fails the test on anything but a ConfigMap get).
func TestBrandingStore_WriteIdentityIsTheWriteClients(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	answerSelfReview(cs, "caller-user")
	store := newTestBrandingStore(t, cs)

	saved, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Equal(t, "caller-user", saved.WriteIdentity)
	actions := cs.Actions()
	require.GreaterOrEqual(t, len(actions), 2)
	assert.Equal(t, "update", actions[len(actions)-2].GetVerb(), "the review follows the update on the same client")
	assert.Equal(t, "selfsubjectreviews", actions[len(actions)-1].GetResource().Resource)

	reset, err := store.Reset(context.Background(), branding.DefaultBrand, "admin", saved.ResourceVersion)
	require.NoError(t, err)
	assert.Equal(t, "caller-user", reset.WriteIdentity)
	assert.Equal(t, 2, selfReviews(cs))

	// A reset that writes nothing reviews nothing.
	again, err := store.Reset(context.Background(), branding.DefaultBrand, "admin", reset.ResourceVersion)
	require.NoError(t, err)
	assert.Empty(t, again.WriteIdentity)
	assert.Equal(t, 2, selfReviews(cs))
}

// Off OpenShift no review is made, and a failed review leaves the field empty without failing the write.
func TestBrandingStore_WriteIdentityEmptyWithoutReview(t *testing.T) {
	cs := newVersionedClientset(brandConfigMap("7", nil, nil))
	answerSelfReview(cs, "caller-user")
	store := newTestBrandingStore(t, cs)
	store.reviewWriter = false
	saved, err := store.Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Empty(t, saved.WriteIdentity)
	assert.Zero(t, selfReviews(cs))

	failing := newVersionedClientset(brandConfigMap("7", nil, nil))
	failing.PrependReactor("create", "selfsubjectreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("review not available")
	})
	saved, err = newTestBrandingStore(t, failing).Save(context.Background(), branding.DefaultBrand, BrandingContent{ProductName: "Acme"}, "admin", "7")
	require.NoError(t, err)
	assert.Empty(t, saved.WriteIdentity)
	assert.Equal(t, "Acme", storedBrand(t, failing).Data[branding.KeyProductName])
}

func TestBrandingStore_ResetOfTheOperatorsEmptyConfigMapWritesNothing(t *testing.T) {
	cs := newVersionedClientset(emptyBrandConfigMap("3"))
	_, err := newTestBrandingStore(t, cs).Reset(context.Background(), branding.DefaultBrand, "admin", "3")
	require.NoError(t, err)
	assert.Empty(t, configMapWrites(cs))
}

func TestNewRepositories_BrandingNamespace(t *testing.T) {
	cs := fake.NewSimpleClientset()
	ns := func(cfg RepositoriesConfig) string {
		cfg.SAClientset = cs
		return NewRepositories(cfg).BrandingSettings.(*ConfigMapBrandingSettingsStore).Namespace()
	}
	assert.Equal(t, "apps-ns", ns(RepositoriesConfig{Namespace: "apps-ns"}), "defaults to the applications namespace")
	assert.Equal(t, "brands", ns(RepositoriesConfig{Namespace: "apps-ns", BrandingNamespace: "brands"}))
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
	stored, err := newTestBrandingStore(t, newVersionedClientset(cm)).Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{
		"logo-light.svg": []byte(cm.Data["logo-light.svg"]),
		"favicon.png":    cm.BinaryData["favicon.png"],
	}, stored.Files, "slot files come from data and binaryData; other data keys are not files")
}

func TestBrandingStore_GetPrefersBinaryDataForTheSameKey(t *testing.T) {
	cm := fromFileBrand("7")
	cm.BinaryData["logo-light.svg"] = []byte("binary")
	stored, err := newTestBrandingStore(t, newVersionedClientset(cm)).Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)
	assert.Equal(t, []byte("binary"), stored.Files["logo-light.svg"])
}

func TestBrandingStore_SaveKeepsFilesFromDataInBinaryData(t *testing.T) {
	cs := newVersionedClientset(fromFileBrand("7"))
	store := newTestBrandingStore(t, cs)
	before, err := store.Get(context.Background(), branding.DefaultBrand)
	require.NoError(t, err)

	content := before.BrandingContent
	content.AboutText = "About Acme"
	_, err = store.Save(context.Background(), branding.DefaultBrand, content, "admin-user", "7")
	require.NoError(t, err)

	cm := storedBrand(t, cs)
	assert.Equal(t, map[string]string{branding.KeyProductName: "Acme", branding.KeyAboutText: "About Acme"}, cm.Data)
	assert.Equal(t, map[string][]byte{
		"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`),
		"favicon.png":    pngFile,
	}, cm.BinaryData, "the SVG moves from data to binaryData with the same bytes")
	parsed, err := branding.ParseStored(cm.Data, cm.BinaryData)
	require.NoError(t, err, "core-bff's own load accepts what a save wrote")
	assert.Len(t, parsed.Files, 2)
}
