//go:build integration

package controller_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/opendatahub-io/odh-platform-utilities/api/common"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
	ctrlpkg "github.com/opendatahub-io/odh-dashboard/dashboard-operator/internal/controller"
)

const (
	defaultBrandConfigMap = "dashboard-brand-default"
	brandMarkerLabel      = "dashboard.opendatahub.io/brand"
	portalBrandRBACName   = "maas-portal-dashboard-brand"
)

func newBrandReconciler(t *testing.T) *ctrlpkg.DashboardReconciler {
	t.Helper()
	base := createIntegrationManifests(t, []string{"maas", "gen-ai"})
	writeMaaSPortalManifest(t, base)
	return &ctrlpkg.DashboardReconciler{
		Client: k8sClient, APIReader: k8sClient, Scheme: k8sClient.Scheme(), ManifestsBasePath: base,
		Platform: cluster.SelfManagedRhoai, Namespace: integrationNamespace, ApplicationsNamespace: integrationNamespace,
	}
}

func brandDashboardSpec(core common.ManagementState, portal string) v1alpha1.DashboardSpec {
	return v1alpha1.DashboardSpec{
		ManagementSpec: common.ManagementSpec{ManagementState: core},
		Gateway:        &v1alpha1.GatewaySpec{Domain: "test.example.com"},
		Modules:        disableAllModulesExcept("maas", "genAi"),
		MaaSPortal:     &v1alpha1.MaaSPortalSpec{ManagementState: portal},
		Observability:  &v1alpha1.ObservabilitySpec{Enabled: false},
	}
}

// startBrandTest clears stray brand ConfigMaps from prior cases, applies a
// Dashboard CR, and hooks teardown via t.Cleanup.
func startBrandTest(t *testing.T, r *ctrlpkg.DashboardReconciler, spec v1alpha1.DashboardSpec) {
	t.Helper()
	brand := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: defaultBrandConfigMap, Namespace: integrationNamespace}}
	deleteIgnoreNotFound(t, brand)
	require.NoError(t, k8sClient.Create(context.Background(), newDashboard(spec)))
	t.Cleanup(func() {
		deleteDashboard(t)
		cleanupMaaSPortalResources(t, r)
		cleanupModuleResources(t)
		deleteIgnoreNotFound(t, brand)
	})
}

func setManagementStates(t *testing.T, core common.ManagementState, portal string) {
	t.Helper()
	dashboard := getDashboard(t)
	dashboard.Spec.ManagementState = core
	dashboard.Spec.MaaSPortal = &v1alpha1.MaaSPortalSpec{ManagementState: portal}
	require.NoError(t, k8sClient.Update(context.Background(), dashboard))
}

func assertEmptyDefaultBrand(t *testing.T) {
	t.Helper()
	brand := getConfigMap(t, defaultBrandConfigMap)
	require.NotNil(t, brand, "the operator creates the default brand ConfigMap")
	assert.Equal(t, map[string]string{brandMarkerLabel: "default"}, brand.Labels, "only the brand marker label; no part-of label teardown selects on")
	assert.Empty(t, brand.Data)
	assert.Empty(t, brand.BinaryData)
	assert.Empty(t, brand.Annotations)
	assert.Empty(t, brand.OwnerReferences, "no owner reference, so deleting the Dashboard does not collect it")
}

// After the operator provisions the brand ConfigMap a single time, later
// reconciles must not mutate admin content—even when management state is Removed.
func TestIntegration_DefaultBrandConfigMap_CreatedOnceAndKept(t *testing.T) {
	ctx := context.Background()
	r := newBrandReconciler(t)
	startBrandTest(t, r, brandDashboardSpec(common.Managed, "Removed"))

	// The first reconcile only adds the finalizer.
	reconcile(t, r)
	reconcile(t, r)
	assertEmptyDefaultBrand(t)

	// Simulate an administrator persisting full brand payload: Data, BinaryData, Labels, Annotations.
	brand := getConfigMap(t, defaultBrandConfigMap)
	brand.Data = map[string]string{"productName": "Acme AI"}
	brand.BinaryData = map[string][]byte{"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)}
	brand.Labels = map[string]string{brandMarkerLabel: "default", "example.com/edited-by": "admin"}
	brand.Annotations = map[string]string{"example.com/note": "kept"}
	require.NoError(t, k8sClient.Update(ctx, brand))
	saved := getConfigMap(t, defaultBrandConfigMap)

	reconcile(t, r)
	reconcile(t, r)
	assertBrandUnchanged(t, saved)

	// Seed a part-of=dashboard ConfigMap so we can confirm Removed-state teardown actually deletes it.
	control := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: "brand-teardown-control", Namespace: integrationNamespace,
		Labels: map[string]string{labels.PlatformPartOf: "dashboard"},
	}}
	require.NoError(t, k8sClient.Create(ctx, control))
	t.Cleanup(func() { deleteIgnoreNotFound(t, control) })

	setManagementStates(t, "Removed", "Removed")
	reconcile(t, r)
	reconcile(t, r)
	assertGone(t, &corev1.ConfigMap{}, types.NamespacedName{Name: control.Name, Namespace: integrationNamespace})
	assertBrandUnchanged(t, saved)

	// Return core management to Managed; the stored brand must remain untouched.
	setManagementStates(t, common.Managed, "Removed")
	reconcile(t, r)
	assertBrandUnchanged(t, saved)
}

// A deleted brand ConfigMap comes back empty, with its label, at the next reconcile. The watch
// in TestIntegration_BrandConfigMapDeleteEnqueuesDashboard makes that reconcile happen at once.
func TestIntegration_DefaultBrandConfigMap_RecreatedAfterDelete(t *testing.T) {
	ctx := context.Background()
	r := newBrandReconciler(t)
	startBrandTest(t, r, brandDashboardSpec(common.Managed, "Removed"))
	reconcile(t, r)
	reconcile(t, r)

	brand := getConfigMap(t, defaultBrandConfigMap)
	require.NotNil(t, brand)
	brand.Data = map[string]string{"productName": "Acme AI"}
	require.NoError(t, k8sClient.Update(ctx, brand))
	firstUID := brand.UID
	require.NoError(t, k8sClient.Delete(ctx, brand))
	assertGone(t, &corev1.ConfigMap{}, types.NamespacedName{Name: defaultBrandConfigMap, Namespace: integrationNamespace})

	reconcile(t, r)
	assertEmptyDefaultBrand(t)
	assert.NotEqual(t, firstUID, getConfigMap(t, defaultBrandConfigMap).UID, "a new, empty ConfigMap")
}

func assertBrandUnchanged(t *testing.T, saved *corev1.ConfigMap) {
	t.Helper()
	current := getConfigMap(t, defaultBrandConfigMap)
	require.NotNil(t, current, "the brand ConfigMap must survive")
	assert.Equal(t, saved.ResourceVersion, current.ResourceVersion, "no write of any kind")
	assert.Equal(t, saved.Data, current.Data)
	assert.Equal(t, saved.BinaryData, current.BinaryData)
	assert.Equal(t, saved.Labels, current.Labels)
	assert.Equal(t, saved.Annotations, current.Annotations)
}

// Portal-only topology (dashboard Removed, MaaS portal Managed) still materializes
// the default brand ConfigMap and binds get-by-name on it for the portal SA.
func TestIntegration_DefaultBrandConfigMap_PortalOnly(t *testing.T) {
	r := newBrandReconciler(t)
	startBrandTest(t, r, brandDashboardSpec("Removed", "Managed"))

	reconcile(t, r)
	reconcile(t, r)
	assertEmptyDefaultBrand(t)

	role := &rbacv1.Role{}
	require.NoError(t, k8sClient.Get(context.Background(), types.NamespacedName{Name: portalBrandRBACName, Namespace: integrationNamespace}, role))
	assert.Equal(t, []rbacv1.PolicyRule{{
		APIGroups:     []string{""},
		Resources:     []string{"configmaps"},
		ResourceNames: []string{defaultBrandConfigMap},
		Verbs:         []string{"get"},
	}}, role.Rules)
	binding := &rbacv1.RoleBinding{}
	require.NoError(t, k8sClient.Get(context.Background(), types.NamespacedName{Name: portalBrandRBACName, Namespace: integrationNamespace}, binding))
	assert.Equal(t, rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: portalBrandRBACName}, binding.RoleRef)
	assert.Equal(t, []rbacv1.Subject{{Kind: "ServiceAccount", Name: "maas-portal", Namespace: integrationNamespace}}, binding.Subjects)

	// When the portal goes Removed, RBAC for brand read disappears while the ConfigMap persists.
	saved := getConfigMap(t, defaultBrandConfigMap)
	setManagementStates(t, "Removed", "Removed")
	reconcile(t, r)
	assertGone(t, &rbacv1.Role{}, types.NamespacedName{Name: portalBrandRBACName, Namespace: integrationNamespace})
	assertGone(t, &rbacv1.RoleBinding{}, types.NamespacedName{Name: portalBrandRBACName, Namespace: integrationNamespace})
	assertBrandUnchanged(t, saved)
}

// If neither dashboard nor portal is Managed, no consumer needs branding and the
// operator should skip creating the default ConfigMap.
func TestIntegration_DefaultBrandConfigMap_NotCreatedWhenNothingIsManaged(t *testing.T) {
	r := newBrandReconciler(t)
	startBrandTest(t, r, brandDashboardSpec("Removed", "Removed"))

	reconcile(t, r)
	reconcile(t, r)
	assert.Nil(t, getConfigMap(t, defaultBrandConfigMap))
}
