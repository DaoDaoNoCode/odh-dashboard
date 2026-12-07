package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
)

func defaultBrandKey() client.ObjectKey {
	return client.ObjectKey{Name: brandConfigMapName(defaultBrandName), Namespace: maasPortalTestNamespace}
}

func TestBrandConfigMapName(t *testing.T) {
	assert.Equal(t, "dashboard-brand-default", brandConfigMapName(defaultBrandName))
}

func TestEnsureDefaultBrandConfigMap_CreatesEmptyMarkedConfigMap(t *testing.T) {
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).Build()
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: maasPortalTestNamespace}

	require.NoError(t, r.ensureDefaultBrandConfigMap(context.Background()))

	brand := &corev1.ConfigMap{}
	require.NoError(t, cli.Get(context.Background(), defaultBrandKey(), brand))
	assert.Equal(t, map[string]string{"dashboard.opendatahub.io/brand": "default"}, brand.Labels)
	assert.Empty(t, brand.Data)
	assert.Empty(t, brand.BinaryData)
	assert.Empty(t, brand.Annotations)
	assert.Empty(t, brand.OwnerReferences)
}

func TestEnsureDefaultBrandConfigMap_NeverWritesAnExistingConfigMap(t *testing.T) {
	existing := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "dashboard-brand-default", Namespace: maasPortalTestNamespace,
			Labels:      map[string]string{"example.com/edited-by": "admin"},
			Annotations: map[string]string{"example.com/note": "kept"},
		},
		Data:       map[string]string{"productName": "Acme AI"},
		BinaryData: map[string][]byte{"logo-light.svg": []byte("<svg/>")},
	}
	writes := 0
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).WithObjects(existing).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			writes++
			return c.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			writes++
			return c.Update(ctx, obj, opts...)
		},
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			writes++
			return c.Patch(ctx, obj, patch, opts...)
		},
	}).Build()
	before := &corev1.ConfigMap{}
	require.NoError(t, cli.Get(context.Background(), defaultBrandKey(), before))
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: maasPortalTestNamespace}

	for range 3 {
		require.NoError(t, r.ensureDefaultBrandConfigMap(context.Background()))
	}

	after := &corev1.ConfigMap{}
	require.NoError(t, cli.Get(context.Background(), defaultBrandKey(), after))
	assert.Equal(t, before, after)
	assert.Zero(t, writes, "an existing brand ConfigMap is never written")
}

func TestEnsureDefaultBrandConfigMap_CreateRaceIsNotAnError(t *testing.T) {
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, "dashboard-brand-default")
		},
	}).Build()
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: maasPortalTestNamespace}

	assert.NoError(t, r.ensureDefaultBrandConfigMap(context.Background()))
}

func TestReconcileDefaultBrand_FailureRetriesWithoutFailing(t *testing.T) {
	apiErr := errors.New("api down")
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return apiErr
		},
	}).Build()
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: maasPortalTestNamespace}

	err := r.ensureDefaultBrandConfigMap(context.Background())
	require.ErrorIs(t, err, apiErr)
	assert.Equal(t, maasPortalRetryInterval, r.reconcileDefaultBrand(context.Background()))
}

func TestReconcileDefaultBrand_SuccessHasNoRetry(t *testing.T) {
	r := &DashboardReconciler{Client: fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).Build(), ApplicationsNamespace: maasPortalTestNamespace}

	assert.Equal(t, time.Duration(0), r.reconcileDefaultBrand(context.Background()))
}

func TestDeleteLabeledMaaSPortalRBACResources_DeletesBrandGrantAndKeepsBrand(t *testing.T) {
	portalLabels := map[string]string{labels.PlatformPartOf: maasPortalPartOf}
	labelled := []client.Object{
		&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: maasPortalDashboardBrandResourceName, Namespace: maasPortalTestNamespace, Labels: portalLabels}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: maasPortalDashboardBrandResourceName, Namespace: maasPortalTestNamespace, Labels: portalLabels}},
	}
	kept := []client.Object{
		&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: maasPortalDashboardBrandResourceName, Namespace: "other-namespace", Labels: portalLabels}},
		&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "unrelated-portal-role", Namespace: maasPortalTestNamespace, Labels: portalLabels}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: maasPortalDashboardBrandResourceName + "-unlabelled", Namespace: maasPortalTestNamespace}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "dashboard-brand-default", Namespace: maasPortalTestNamespace, Labels: map[string]string{brandLabel: defaultBrandName}}},
	}
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).WithObjects(labelled...).WithObjects(kept...).Build()
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: maasPortalTestNamespace}

	require.NoError(t, r.deleteLabeledMaaSPortalRBACResources(context.Background()))

	for _, object := range labelled {
		err := cli.Get(context.Background(), client.ObjectKeyFromObject(object), object.DeepCopyObject().(client.Object))
		assert.True(t, apierrors.IsNotFound(err), "%T %s should be deleted", object, object.GetName())
	}
	for _, object := range kept {
		err := cli.Get(context.Background(), client.ObjectKeyFromObject(object), object.DeepCopyObject().(client.Object))
		assert.NoError(t, err, "%T %s/%s must survive", object, object.GetNamespace(), object.GetName())
	}
}

// Dashboard deletion triggers finalizer teardown but leaves the brand ConfigMap in place.
func TestReconcileDeletion_KeepsDefaultBrandConfigMap(t *testing.T) {
	s := maasPortalScheme(t)
	dashboard := &v1alpha1.Dashboard{ObjectMeta: metav1.ObjectMeta{
		Name:              v1alpha1.DashboardInstanceName,
		Finalizers:        []string{dashboardFinalizer},
		DeletionTimestamp: &metav1.Time{Time: time.Now()},
	}}
	brand := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dashboard-brand-default", Namespace: maasPortalTestNamespace, Labels: map[string]string{brandLabel: defaultBrandName}},
		Data:       map[string]string{"productName": "Acme AI"},
	}
	cli := fake.NewClientBuilder().WithScheme(s).WithObjects(dashboard, brand).Build()
	r := &DashboardReconciler{Client: cli, Scheme: s, ApplicationsNamespace: maasPortalTestNamespace, Platform: cluster.SelfManagedRhoai}

	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: v1alpha1.DashboardInstanceName}})
	require.NoError(t, err)

	kept := &corev1.ConfigMap{}
	require.NoError(t, cli.Get(context.Background(), defaultBrandKey(), kept))
	assert.Equal(t, brand.Data, kept.Data)
}

func TestBrandNamespace_DefaultsToApplicationsNamespace(t *testing.T) {
	r := &DashboardReconciler{ApplicationsNamespace: "apps-ns", Namespace: "operator-ns"}

	assert.Equal(t, "apps-ns", r.brandNamespace())
}

// Only the brand Role and RoleBinding move to the brand namespace; the binding's
// subject still names the portal service account in its own namespace.
func TestSetMaaSPortalBrandNamespace(t *testing.T) {
	object := func(kind, name string) unstructured.Unstructured {
		u := unstructured.Unstructured{}
		u.SetKind(kind)
		u.SetName(name)
		u.SetNamespace("apps-ns")
		return u
	}
	binding := object("RoleBinding", maasPortalDashboardBrandResourceName)
	binding.Object["subjects"] = []interface{}{map[string]interface{}{"kind": "ServiceAccount", "name": maasPortalDeploymentName, "namespace": "apps-ns"}}
	resources := []unstructured.Unstructured{
		object("Role", maasPortalDashboardBrandResourceName),
		binding,
		object("Role", maasPortalRhodsOperatorSubscriptionResourceName),
		object("ConfigMap", maasPortalDashboardBrandResourceName),
	}

	setMaaSPortalBrandNamespace(resources, "brand-ns")

	assert.Equal(t, "brand-ns", resources[0].GetNamespace())
	assert.Equal(t, "brand-ns", resources[1].GetNamespace())
	assert.Equal(t, "apps-ns", resources[1].Object["subjects"].([]interface{})[0].(map[string]interface{})["namespace"])
	assert.Equal(t, "apps-ns", resources[2].GetNamespace())
	assert.Equal(t, "apps-ns", resources[3].GetNamespace())
}
