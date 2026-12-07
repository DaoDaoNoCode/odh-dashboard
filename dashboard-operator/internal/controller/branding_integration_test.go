//go:build integration

package controller_test

// RHAISTRAT-3163 POC: exercises dashboard-branding-settings ConfigMap handling against a real API server from start to finish.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/odh-platform-utilities/api/common"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
	ctrlpkg "github.com/opendatahub-io/odh-dashboard/dashboard-operator/internal/controller"
)

const (
	brandingSettingsCM      = ctrlpkg.BrandingSettingsConfigMapName
	dashboardBrandingCM     = "dashboard-branding"
	portalBrandingCM        = "maas-portal-branding"
	brandingHashAnnotation  = "dashboard.opendatahub.io/branding-hash"
	brandingSourceVersion   = "dashboard.opendatahub.io/branding-source-version"
	brandingStatus          = "dashboard.opendatahub.io/branding-status"
	brandingStatusVersion   = "dashboard.opendatahub.io/branding-status-version"
	brandingStatusMessage   = "dashboard.opendatahub.io/branding-status-message"
	brandingConditionType   = "BrandingApplied"
	brandingTestLogoSVG     = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`
	brandingTestPortalSVG   = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><circle r="5" cx="5" cy="5"/></svg>`
	brandingTestScriptedSVG = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	brandingMaxFileBytes    = 128 * 1024
)

// writeDashboardDeploymentFixture drops a minimal RHOAI dashboard Deployment into the manifest tree
// so integration tests can read the default dashboard branding hash from manifests.
func writeDashboardDeploymentFixture(t *testing.T, base string) {
	t.Helper()
	overlay := filepath.Join(base, "rhoai")
	require.NoError(t, os.WriteFile(filepath.Join(overlay, "kustomization.yaml"), []byte(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - configmap.yaml
  - deployment.yaml
`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(overlay, "deployment.yaml"), []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: rhods-dashboard
spec:
  replicas: 1
  selector:
    matchLabels:
      app: rhods-dashboard
  template:
    metadata:
      labels:
        app: rhods-dashboard
    spec:
      containers:
      - name: core-bff
        image: registry.example.com/core-bff:latest
`), 0644))
}

func newBrandingReconciler(t *testing.T) *ctrlpkg.DashboardReconciler {
	t.Helper()
	base := createIntegrationManifests(t, []string{"maas", "gen-ai"})
	writeMaaSPortalManifest(t, base)
	writeDashboardDeploymentFixture(t, base)
	return &ctrlpkg.DashboardReconciler{
		Client:                k8sClient,
		Scheme:                k8sClient.Scheme(),
		ManifestsBasePath:     base,
		Platform:              cluster.SelfManagedRhoai,
		Namespace:             integrationNamespace,
		ApplicationsNamespace: integrationNamespace,
	}
}

func brandingDashboardSpec(core, portal string) v1alpha1.DashboardSpec {
	return v1alpha1.DashboardSpec{
		ManagementSpec: common.ManagementSpec{ManagementState: common.ManagementState(core)},
		Gateway:        &v1alpha1.GatewaySpec{Domain: "test.example.com"},
		Modules:        disableAllModulesExcept("maas", "genAi"),
		MaaSPortal:     &v1alpha1.MaaSPortalSpec{ManagementState: portal},
	}
}

// acmeSettings returns settings ConfigMap keys where product branding differs from portal branding.
func acmeSettings() map[string]string {
	return map[string]string{
		"productName":           "Acme AI Cloud",
		"portalName":            "Acme Model Portal",
		"logo-light.svg":        brandingTestLogoSVG,
		"favicon.svg":           brandingTestLogoSVG,
		"portal-logo-light.svg": brandingTestPortalSVG,
		"portal-favicon.svg":    brandingTestPortalSVG,
	}
}

// withSettings duplicates base and merges the supplied changes into that duplicate.
func withSettings(base, changes map[string]string) map[string]string {
	out := maps.Clone(base)
	maps.Copy(out, changes)
	return out
}

func withoutSettings(base map[string]string, keys ...string) map[string]string {
	out := maps.Clone(base)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

// testPNGBody produces a byte slice of the requested length that passes the operator's PNG checks.
func testPNGBody(size int) []byte {
	return append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, size-8)...)
}

func createBrandingSettings(t *testing.T, data map[string]string, binaryData map[string][]byte) {
	t.Helper()
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: brandingSettingsCM, Namespace: integrationNamespace},
		Data:       data,
		BinaryData: binaryData,
	}
	require.NoError(t, k8sClient.Create(context.Background(), cm))
}

// setBrandingSettings replaces the settings ConfigMap Data and BinaryData entirely.
func setBrandingSettings(t *testing.T, data map[string]string, binaryData map[string][]byte) {
	t.Helper()
	cm := getConfigMap(t, brandingSettingsCM)
	require.NotNil(t, cm)
	cm.Data = data
	cm.BinaryData = binaryData
	require.NoError(t, k8sClient.Update(context.Background(), cm))
}

func deleteBrandingSettings(t *testing.T) {
	t.Helper()
	require.NoError(t, k8sClient.Delete(context.Background(),
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: brandingSettingsCM, Namespace: integrationNamespace}}))
}

func brandingSettingsVersion(t *testing.T) string {
	t.Helper()
	cm := getConfigMap(t, brandingSettingsCM)
	require.NotNil(t, cm)
	return cm.ResourceVersion
}

// assertBrandingStatus checks branding status annotations the operator sets on the generated dashboard ConfigMap.
func assertBrandingStatus(t *testing.T, cm *corev1.ConfigMap, status, statusVersion, sourceVersion string) {
	t.Helper()
	require.NotNil(t, cm)
	assert.Equal(t, status, cm.Annotations[brandingStatus], "status")
	assert.Equal(t, statusVersion, cm.Annotations[brandingStatusVersion], "status version")
	assert.Equal(t, sourceVersion, cm.Annotations[brandingSourceVersion], "source version")
}

func cleanupBranding(t *testing.T, r *ctrlpkg.DashboardReconciler) {
	t.Helper()
	deleteDashboard(t)
	cleanupMaaSPortalResources(t, r)
	cleanupModuleResources(t)
	for _, name := range []string{brandingSettingsCM, dashboardBrandingCM, portalBrandingCM} {
		_ = k8sClient.Delete(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: integrationNamespace}})
	}
	finishForegroundDeletions(t)
}

// finishForegroundDeletions blocks until foreground Deployment deletes begun during teardown finish.
// envtest does not run a garbage collector; omitting this lets a Deployment from an earlier test remain Terminating
// and stop the next test from claiming the same resource name.
func finishForegroundDeletions(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list := &appsv1.DeploymentList{}
		require.NoError(t, k8sClient.List(ctx, list, client.InNamespace(integrationNamespace)))
		pending := 0
		for i := range list.Items {
			d := &list.Items[i]
			if d.DeletionTimestamp == nil {
				continue
			}
			pending++
			d.Finalizers = removeFinalizer(d.Finalizers, metav1.FinalizerDeleteDependents)
			if err := k8sClient.Update(ctx, d); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
				require.NoError(t, err)
			}
		}
		if pending == 0 {
			return
		}
		if time.Now().After(deadline) {
			require.Failf(t, "Deployments still being deleted", "%d Deployment(s) did not finish deletion", pending)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func brandingContractOf(t *testing.T, cm *corev1.ConfigMap) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(cm.Data["branding.json"]), &out))
	return out
}

func templateHash(t *testing.T, name string) string {
	t.Helper()
	d := getPortalResource(t, "apps/v1", "Deployment", name)
	if d == nil {
		return "<no deployment>"
	}
	return nestedTemplateAnnotation(d.Object)
}

func nestedTemplateAnnotation(obj map[string]any) string {
	spec, _ := obj["spec"].(map[string]any)
	tmpl, _ := spec["template"].(map[string]any)
	meta, _ := tmpl["metadata"].(map[string]any)
	ann, _ := meta["annotations"].(map[string]any)
	v, _ := ann[brandingHashAnnotation].(string)
	return v
}

func setStates(t *testing.T, core, portal string) {
	t.Helper()
	d := getDashboard(t)
	d.Spec.ManagementState = common.ManagementState(core)
	d.Spec.MaaSPortal = &v1alpha1.MaaSPortalSpec{ManagementState: portal}
	require.NoError(t, k8sClient.Update(context.Background(), d))
}

// finishRollouts marks the named Deployments (by default the dashboard and the portal) as fully rolled
// out at their current generation. envtest runs no Deployment controller, so nothing else does.
func finishRollouts(t *testing.T, names ...string) {
	t.Helper()
	if len(names) == 0 {
		names = []string{"rhods-dashboard", "maas-portal"}
	}
	ctx := context.Background()
	for _, name := range names {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: integrationNamespace}, d); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			require.NoError(t, err)
		}
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		d.Status.ObservedGeneration = d.Generation
		d.Status.Replicas = replicas
		d.Status.UpdatedReplicas = replicas
		d.Status.ReadyReplicas = replicas
		d.Status.AvailableReplicas = replicas
		require.NoError(t, k8sClient.Status().Update(ctx, d))
	}
}

// reconcileAndRollOut reconciles, lets the UIs finish restarting, and reconciles again so the brand
// reads as Applied.
func reconcileAndRollOut(t *testing.T, r *ctrlpkg.DashboardReconciler) {
	t.Helper()
	reconcile(t, r)
	finishRollouts(t)
	reconcile(t, r)
}

// Portal-only lifecycle: branding is applied and updated, then cleared with core Removed and portal Managed.
func TestIntegration_BrandingPortalOnlyLifecycle(t *testing.T) {
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Removed", "Managed"))))

	reconcile(t, r)
	reconcile(t, r)

	// After the first reconcile completes, branding should be live.
	portalCM := getConfigMap(t, portalBrandingCM)
	require.NotNil(t, portalCM, "the portal's generated ConfigMap exists on a portal-only cluster")
	assert.Equal(t, "maas-portal", portalCM.Labels[labels.PlatformPartOf])
	assert.Nil(t, getConfigMap(t, dashboardBrandingCM), "no dashboard ConfigMap while the standard dashboard is Removed")
	contract := brandingContractOf(t, portalCM)
	assert.Equal(t, map[string]any{
		"name":    "Acme Model Portal",
		"logos":   map[string]any{"light": "logo-light.svg"},
		"favicon": "favicon.svg",
	}, contract, "the portal's ConfigMap holds only the portal's name, logo and favicon")
	assert.Equal(t, brandingTestPortalSVG, string(portalCM.BinaryData["logo-light.svg"]), "the portal logo, not the product logo")
	assert.Equal(t, brandingTestPortalSVG, string(portalCM.BinaryData["favicon.svg"]), "the portal favicon, not the product favicon")
	assert.Len(t, portalCM.BinaryData, 2)
	firstHash := templateHash(t, "maas-portal")
	assert.NotEmpty(t, firstHash, "the portal pod template carries the brand hash")
	assert.NotContains(t, portalCM.Annotations, brandingHashAnnotation, "only the pod template carries the hash")
	assert.NotContains(t, portalCM.Annotations, brandingStatus, "only the dashboard's ConfigMap carries the save status")
	d := getDashboard(t)
	assert.Equal(t, "Restarting", conditionReason(d, brandingConditionType), "not applied before the portal has restarted")
	assert.Equal(t, "Brand saved; waiting for the MaaS portal to restart with it", conditionMessage(d, brandingConditionType))
	finishRollouts(t)
	reconcile(t, r)
	d = getDashboard(t)
	assert.Equal(t, metav1.ConditionTrue, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "Applied", conditionReason(d, brandingConditionType))
	assert.Equal(t, "Brand applied to the MaaS portal", conditionMessage(d, brandingConditionType))

	// With unchanged settings, another reconcile must leave hashes and workloads alone.
	reconcile(t, r)
	assert.Equal(t, firstHash, templateHash(t, "maas-portal"))

	// Edit the portal display name in settings.
	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"portalName": "Acme Inference Portal"}), nil)
	reconcile(t, r)
	assert.Equal(t, "Acme Inference Portal", brandingContractOf(t, getConfigMap(t, portalBrandingCM))["name"])
	secondHash := templateHash(t, "maas-portal")
	assert.NotEqual(t, firstHash, secondHash, "a changed brand restarts the portal")

	// Replace a single file entry in the settings ConfigMap.
	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{
		"portalName":            "Acme Inference Portal",
		"portal-logo-light.svg": brandingTestLogoSVG,
	}), nil)
	reconcile(t, r)
	assert.NotEqual(t, secondHash, templateHash(t, "maas-portal"), "a changed file restarts the portal")

	// Delete the settings ConfigMap and expect branding to go away.
	deleteBrandingSettings(t)
	reconcile(t, r)
	assert.Nil(t, getConfigMap(t, portalBrandingCM))
	assert.Empty(t, templateHash(t, "maas-portal"), "removing the brand drops the hash, which restarts the portal")
	assert.Empty(t, conditionStatus(getDashboard(t), brandingConditionType), "no condition without a brand")
}

// Invalid settings: the operator declines them, keeps the prior good brand, and reports the reason on
// the Dashboard condition and the generated dashboard ConfigMap.
func TestIntegration_BrandingInvalidInput(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r) // first reconcile attaches the finalizer

	// No settings ConfigMap: brand and condition should both stay absent.
	reconcile(t, r)
	assert.Empty(t, conditionStatus(getDashboard(t), brandingConditionType))
	assert.Nil(t, getConfigMap(t, dashboardBrandingCM))
	assert.Nil(t, getConfigMap(t, portalBrandingCM))

	// Failed first brand: the operator does not create a generated ConfigMap just to record status.
	createBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"logo-lite.svg": brandingTestLogoSVG}), nil)
	reconcile(t, r)
	d := getDashboard(t)
	assert.Equal(t, metav1.ConditionFalse, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "UnknownKey", conditionReason(d, brandingConditionType))
	assert.Nil(t, getConfigMap(t, dashboardBrandingCM), "a refused first brand creates no generated ConfigMap")
	assert.Nil(t, getConfigMap(t, portalBrandingCM))
	// envtest keeps Ready False because portal pods never become ready; that behavior is outside branding.
	assert.NotEqual(t, "UnknownKey", conditionReason(d, "Ready"), "a refused brand does not feed Ready")

	// Valid settings apply; the generated dashboard ConfigMap records the settings version it consumed
	// once both UIs have restarted with it.
	setBrandingSettings(t, acmeSettings(), nil)
	reconcile(t, r)
	goodVersion := brandingSettingsVersion(t)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Restarting", goodVersion, "")
	finishRollouts(t)
	reconcile(t, r)
	good := getConfigMap(t, dashboardBrandingCM)
	assertBrandingStatus(t, good, "Applied", goodVersion, goodVersion)
	assert.Contains(t, good.Annotations, brandingStatusMessage)
	assert.Empty(t, good.Annotations[brandingStatusMessage], "no message when applied")
	goodPortal := getConfigMap(t, portalBrandingCM)
	require.NotNil(t, goodPortal)
	dashHash := templateHash(t, "rhods-dashboard")
	portalHash := templateHash(t, "maas-portal")
	require.NotEmpty(t, dashHash)
	require.NotEmpty(t, portalHash)

	refusals := []struct {
		name       string
		data       map[string]string
		binaryData map[string][]byte
		reason     string
		message    string
	}{
		{
			name:    "unknown key",
			data:    withSettings(acmeSettings(), map[string]string{"logo-lite.svg": brandingTestLogoSVG}),
			reason:  "UnknownKey",
			message: `ConfigMap dashboard-branding-settings has unknown key(s) "logo-lite.svg"`,
		},
		{
			name:   "script in an SVG",
			data:   withSettings(acmeSettings(), map[string]string{"logo-light.svg": brandingTestScriptedSVG}),
			reason: "AssetInvalid",
		},
		{
			name:       "two files for one slot",
			data:       acmeSettings(),
			binaryData: map[string][]byte{"logo-light.png": testPNGBody(64)},
			reason:     "ConflictingKeys",
		},
		{
			name:   "dark logo without a light logo",
			data:   withSettings(withoutSettings(acmeSettings(), "logo-light.svg"), map[string]string{"logo-dark.svg": brandingTestLogoSVG}),
			reason: "AssetKeyMissing",
		},
		{
			name:   "missing productName",
			data:   withoutSettings(acmeSettings(), "productName"),
			reason: "InvalidName",
		},
		{
			name:   "markup in the name",
			data:   withSettings(acmeSettings(), map[string]string{"productName": "<b>Acme</b>"}),
			reason: "InvalidName",
		},
		{
			name:   "unsupported file type",
			data:   withSettings(acmeSettings(), map[string]string{"portal-favicon.gif": "GIF89a"}),
			reason: "UnknownKey",
		},
	}
	for _, c := range refusals {
		t.Run(c.name, func(t *testing.T) {
			setBrandingSettings(t, c.data, c.binaryData)
			reconcile(t, r)
			refusedVersion := brandingSettingsVersion(t)

			d := getDashboard(t)
			assert.Equal(t, metav1.ConditionFalse, conditionStatus(d, brandingConditionType))
			assert.Equal(t, c.reason, conditionReason(d, brandingConditionType))

			kept := getConfigMap(t, dashboardBrandingCM)
			require.NotNil(t, kept)
			assert.Equal(t, good.Data, kept.Data, "the dashboard keeps its last applied brand")
			assert.Equal(t, good.BinaryData, kept.BinaryData)
			keptPortal := getConfigMap(t, portalBrandingCM)
			require.NotNil(t, keptPortal)
			assert.Equal(t, goodPortal.Data, keptPortal.Data, "the portal keeps its last applied brand")
			assert.Equal(t, goodPortal.BinaryData, keptPortal.BinaryData)
			assert.Equal(t, dashHash, templateHash(t, "rhods-dashboard"), "a refused brand does not restart the dashboard")
			assert.Equal(t, portalHash, templateHash(t, "maas-portal"), "a refused brand does not restart the portal")

			assertBrandingStatus(t, kept, "Invalid", refusedVersion, goodVersion)
			msg := kept.Annotations[brandingStatusMessage]
			assert.NotEmpty(t, msg)
			assert.Contains(t, conditionMessage(d, brandingConditionType), msg, "the annotation carries the refusal message")
			if c.message != "" {
				assert.Equal(t, c.message, msg)
			}
		})
	}

	// Put back valid settings aligned with the last brand: no UI restart, status back to Applied.
	setBrandingSettings(t, acmeSettings(), nil)
	reconcile(t, r)
	latest := brandingSettingsVersion(t)
	back := getConfigMap(t, dashboardBrandingCM)
	assertBrandingStatus(t, back, "Applied", latest, latest)
	assert.Empty(t, back.Annotations[brandingStatusMessage])
	assert.Equal(t, good.Data, back.Data)
	assert.Equal(t, dashHash, templateHash(t, "rhods-dashboard"))
	assert.Equal(t, portalHash, templateHash(t, "maas-portal"))
	assert.Equal(t, "Applied", conditionReason(getDashboard(t), brandingConditionType))
}

// Walks each core versus portal management-state pair, including when
// one side is Removed while the other stays up.
func TestIntegration_BrandingOperandMatrix(t *testing.T) {
	tests := []struct {
		core, portal  string
		wantDashboard bool
		wantPortal    bool
	}{
		{core: "Managed", portal: "Managed", wantDashboard: true, wantPortal: true},
		{core: "Managed", portal: "Removed", wantDashboard: true},
		{core: "Removed", portal: "Managed", wantPortal: true},
		{core: "Removed", portal: "Removed"},
	}
	for _, tt := range tests {
		t.Run("standard "+tt.core+", portal "+tt.portal, func(t *testing.T) {
			r := newBrandingReconciler(t)
			t.Cleanup(func() { cleanupBranding(t, r) })
			createBrandingSettings(t, acmeSettings(), nil)
			require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec(tt.core, tt.portal))))
			reconcile(t, r)
			reconcileAndRollOut(t, r)

			dash := getConfigMap(t, dashboardBrandingCM)
			portal := getConfigMap(t, portalBrandingCM)
			assert.Equal(t, tt.wantDashboard, dash != nil, "dashboard-branding")
			assert.Equal(t, tt.wantPortal, portal != nil, "maas-portal-branding")
			if dash != nil {
				assert.Equal(t, "dashboard", dash.Labels[labels.PlatformPartOf])
				assert.NotEmpty(t, templateHash(t, "rhods-dashboard"))
				assert.Equal(t, map[string]any{
					"name":    "Acme AI Cloud",
					"logos":   map[string]any{"light": "logo-light.svg"},
					"favicon": "favicon.svg",
				}, brandingContractOf(t, dash), "the dashboard's ConfigMap holds only the dashboard's name, logo and favicon")
				assert.Equal(t, brandingTestLogoSVG, string(dash.BinaryData["logo-light.svg"]))
				assert.Equal(t, brandingTestLogoSVG, string(dash.BinaryData["favicon.svg"]))
				assert.Len(t, dash.BinaryData, 2)
				version := brandingSettingsVersion(t)
				assertBrandingStatus(t, dash, "Applied", version, version)
			}
			if portal != nil {
				assert.Equal(t, "maas-portal", portal.Labels[labels.PlatformPartOf])
				assert.NotEmpty(t, templateHash(t, "maas-portal"))
				assert.NotContains(t, portal.Annotations, brandingSourceVersion)
			}
			wantMessage := map[[2]bool]string{
				{true, true}:   "Brand applied to the dashboard and the MaaS portal",
				{true, false}:  "Brand applied to the dashboard",
				{false, true}:  "Brand applied to the MaaS portal",
				{false, false}: "",
			}[[2]bool{tt.wantDashboard, tt.wantPortal}]
			assert.Equal(t, wantMessage, conditionMessage(getDashboard(t), brandingConditionType), "no condition when no UI is managed")
		})
	}

	t.Run("a change for one UI restarts only that UI", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		dashBefore := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashBefore)
		dashHash := templateHash(t, "rhods-dashboard")
		portalHash := templateHash(t, "maas-portal")
		require.NotEmpty(t, dashHash)
		require.NotEqual(t, dashHash, portalHash, "each UI has its own hash")

		// Changing portal name and logo together should restart only the portal workload.
		changed := withSettings(acmeSettings(), map[string]string{
			"portalName":            "Acme Inference Portal",
			"portal-logo-light.svg": brandingTestLogoSVG,
		})
		setBrandingSettings(t, changed, nil)
		reconcile(t, r)
		assert.NotEqual(t, portalHash, templateHash(t, "maas-portal"), "the portal restarts")
		assert.Equal(t, dashHash, templateHash(t, "rhods-dashboard"), "the dashboard does not restart")
		dashAfter := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashAfter)
		assert.Equal(t, dashBefore.Data, dashAfter.Data, "the dashboard's branding.json is unchanged")
		assert.Equal(t, dashBefore.BinaryData, dashAfter.BinaryData, "the dashboard's files are unchanged")
		version := brandingSettingsVersion(t)
		assert.NotEqual(t, dashBefore.Annotations[brandingSourceVersion], version)
		assertBrandingStatus(t, dashAfter, "Restarting", version, dashBefore.Annotations[brandingSourceVersion])
		finishRollouts(t)
		reconcile(t, r)
		assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)

		// Product name changes hit dashboard branding alone, so only rhods-dashboard should restart.
		portalHash = templateHash(t, "maas-portal")
		setBrandingSettings(t, withSettings(changed, map[string]string{"productName": "Acme Cloud"}), nil)
		reconcile(t, r)
		assert.NotEqual(t, dashHash, templateHash(t, "rhods-dashboard"), "the dashboard restarts")
		assert.Equal(t, portalHash, templateHash(t, "maas-portal"), "the portal does not restart")
	})

	t.Run("standard Managed to Removed while the portal stays", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		require.NotNil(t, getConfigMap(t, dashboardBrandingCM))
		before := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, before)
		settingsVersion := brandingSettingsVersion(t)

		setStates(t, "Removed", "Managed")
		reconcile(t, r)
		reconcile(t, r)
		assert.Nil(t, getConfigMap(t, dashboardBrandingCM), "the standard teardown removes the dashboard's brand")
		after := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, after, "the portal's brand survives the standard teardown")
		assert.Equal(t, before.UID, after.UID, "same object, not deleted and recreated")
		assert.Equal(t, settingsVersion, brandingSettingsVersion(t), "the settings ConfigMap is untouched")
	})

	t.Run("portal Managed to Removed while the standard dashboard stays", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		before := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, before)

		setStates(t, "Managed", "Removed")
		reconcile(t, r)
		reconcile(t, r)
		assert.Nil(t, getConfigMap(t, portalBrandingCM), "the portal's brand goes with the portal")
		after := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, after, "the dashboard's brand survives the portal's removal")
		assert.Equal(t, before.UID, after.UID)
	})

	t.Run("the brand survives both UIs turned off and comes back", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		portalBefore := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, portalBefore)
		require.NotNil(t, getConfigMap(t, dashboardBrandingCM))
		settingsBefore := getConfigMap(t, brandingSettingsCM)

		setStates(t, "Removed", "Removed")
		reconcile(t, r)
		reconcile(t, r)
		assert.Nil(t, getConfigMap(t, dashboardBrandingCM))
		assert.Nil(t, getConfigMap(t, portalBrandingCM))
		assert.Empty(t, conditionStatus(getDashboard(t), brandingConditionType), "no condition when no UI is managed")
		settingsAfter := getConfigMap(t, brandingSettingsCM)
		require.NotNil(t, settingsAfter, "teardown leaves the settings ConfigMap alone")
		assert.Equal(t, settingsBefore.UID, settingsAfter.UID)
		assert.Equal(t, settingsBefore.ResourceVersion, settingsAfter.ResourceVersion)
		finishForegroundDeletions(t)

		setStates(t, "Removed", "Managed")
		reconcile(t, r)
		reconcile(t, r)
		portalAgain := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, portalAgain, "the portal gets its brand back")
		assert.Equal(t, portalBefore.Data, portalAgain.Data)
		assert.Equal(t, portalBefore.BinaryData, portalAgain.BinaryData)
		assert.NotEmpty(t, templateHash(t, "maas-portal"))

		setStates(t, "Managed", "Managed")
		reconcile(t, r)
		reconcileAndRollOut(t, r)
		dashAgain := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashAgain, "the dashboard gets its brand back")
		assert.Equal(t, "Acme AI Cloud", brandingContractOf(t, dashAgain)["name"])
		assertBrandingStatus(t, dashAgain, "Applied", settingsBefore.ResourceVersion, settingsBefore.ResourceVersion)
	})

	t.Run("deleting the settings resets both UIs", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		require.NotNil(t, getConfigMap(t, dashboardBrandingCM))
		require.NotNil(t, getConfigMap(t, portalBrandingCM))
		require.NotEmpty(t, templateHash(t, "rhods-dashboard"))
		require.NotEmpty(t, templateHash(t, "maas-portal"))

		deleteBrandingSettings(t)
		reconcile(t, r)
		assert.Nil(t, getConfigMap(t, dashboardBrandingCM))
		assert.Nil(t, getConfigMap(t, portalBrandingCM))
		assert.Empty(t, templateHash(t, "rhods-dashboard"), "the hash is cleared, which restarts the dashboard")
		assert.Empty(t, templateHash(t, "maas-portal"), "the hash is cleared, which restarts the portal")
		assert.Empty(t, conditionStatus(getDashboard(t), brandingConditionType))
	})
}

func conditionMessage(dashboard *v1alpha1.Dashboard, conditionType string) string {
	for i := range dashboard.Status.Conditions {
		if dashboard.Status.Conditions[i].Type == conditionType {
			return dashboard.Status.Conditions[i].Message
		}
	}
	return ""
}

// Edge cases include refused branding during UI enable/disable, portal asset fallbacks, size limits,
// and reconcile behavior after hand-edited generated ConfigMaps.
func TestIntegration_BrandingEdgeCases(t *testing.T) {
	ctx := context.Background()
	badSettings := withSettings(acmeSettings(), map[string]string{"logo-light.svg": brandingTestScriptedSVG})

	t.Run("refused while a UI is turned on: the new UI stays unbranded", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		portalBefore := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, portalBefore)
		portalHash := templateHash(t, "maas-portal")

		setBrandingSettings(t, badSettings, nil)
		setStates(t, "Managed", "Managed")
		reconcile(t, r)
		reconcile(t, r)

		assert.Nil(t, getConfigMap(t, dashboardBrandingCM), "no generated ConfigMap for a UI turned on while the brand is refused")
		assert.Contains(t, []string{"", "<no deployment>"}, templateHash(t, "rhods-dashboard"), "the dashboard carries no brand hash")
		portalAfter := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, portalAfter)
		assert.Equal(t, portalBefore.Data, portalAfter.Data, "the portal keeps its last applied brand")
		assert.Equal(t, portalBefore.BinaryData, portalAfter.BinaryData)
		assert.Equal(t, portalHash, templateHash(t, "maas-portal"))
		d := getDashboard(t)
		assert.Equal(t, "AssetInvalid", conditionReason(d, brandingConditionType))
		assert.Contains(t, conditionMessage(d, brandingConditionType), "a UI with no earlier brand stays unbranded")
	})

	t.Run("refused while a UI is turned off: its ConfigMap still goes", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		dashBefore := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashBefore)
		require.NotNil(t, getConfigMap(t, portalBrandingCM))

		setBrandingSettings(t, badSettings, nil)
		setStates(t, "Managed", "Removed")
		reconcile(t, r)
		reconcile(t, r)

		assert.Nil(t, getConfigMap(t, portalBrandingCM), "the turned-off portal loses its generated ConfigMap")
		dashAfter := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashAfter)
		assert.Equal(t, dashBefore.Data, dashAfter.Data, "the dashboard keeps its last applied brand")
		assert.Equal(t, dashBefore.BinaryData, dashAfter.BinaryData)
		assert.Equal(t, "AssetInvalid", conditionReason(getDashboard(t), brandingConditionType))
	})

	t.Run("the portal falls back to the product name, logo pair and favicon", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, map[string]string{
			"productName":    "Acme AI Cloud",
			"portalName":     "   ",
			"logo-light.svg": brandingTestLogoSVG,
			"logo-dark.svg":  brandingTestPortalSVG,
			"favicon.svg":    brandingTestLogoSVG,
		}, nil)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)

		want := map[string]any{
			"name":    "Acme AI Cloud",
			"logos":   map[string]any{"light": "logo-light.svg", "dark": "logo-dark.svg"},
			"favicon": "favicon.svg",
		}
		dash := getConfigMap(t, dashboardBrandingCM)
		portal := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, dash)
		require.NotNil(t, portal)
		assert.Equal(t, want, brandingContractOf(t, portal), "a whitespace-only portalName counts as unset")
		assert.Equal(t, want, brandingContractOf(t, dash))
		assert.Equal(t, dash.BinaryData, portal.BinaryData, "the portal shows the product logo pair and favicon")
		assert.Equal(t, brandingTestPortalSVG, string(portal.BinaryData["logo-dark.svg"]))
	})

	// Six slots at the 128 KiB file limit add up to 768 KiB, below the 800 KiB total, so the total
	// cannot be exceeded with six distinct slots; the per-file limit is the one that binds.
	t.Run("every slot at the file limit applies; one byte over keeps the last brand", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		full := testPNGBody(brandingMaxFileBytes)
		files := map[string][]byte{}
		for _, key := range []string{"logo-light.png", "logo-dark.png", "favicon.png", "portal-logo-light.png", "portal-logo-dark.png", "portal-favicon.png"} {
			files[key] = full
		}
		createBrandingSettings(t, map[string]string{"productName": "Acme AI Cloud"}, files)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcileAndRollOut(t, r)
		dash := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dash)
		assert.Len(t, dash.BinaryData, 3)
		assert.Len(t, dash.BinaryData["logo-dark.png"], brandingMaxFileBytes)
		assert.Equal(t, "Applied", conditionReason(getDashboard(t), brandingConditionType))
		dashHash := templateHash(t, "rhods-dashboard")

		over := maps.Clone(files)
		over["portal-favicon.png"] = testPNGBody(brandingMaxFileBytes + 1)
		setBrandingSettings(t, map[string]string{"productName": "Acme AI Cloud"}, over)
		reconcile(t, r)
		d := getDashboard(t)
		assert.Equal(t, "AssetInvalid", conditionReason(d, brandingConditionType))
		assert.Contains(t, conditionMessage(d, brandingConditionType), `"portal-favicon.png" must be 1 to 131072 bytes`)
		kept := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, kept)
		assert.Equal(t, dash.BinaryData, kept.BinaryData)
		assert.Equal(t, dashHash, templateHash(t, "rhods-dashboard"))
		assert.Equal(t, "Invalid", kept.Annotations[brandingStatus])
	})

	t.Run("the About text goes to the dashboard brand only", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		dashHash := templateHash(t, "rhods-dashboard")
		portalHash := templateHash(t, "maas-portal")
		require.NotEmpty(t, dashHash)

		setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"aboutText": "Acme AI Cloud runs on Acme hardware.\r\nSecond line.  "}), nil)
		reconcileAndRollOut(t, r)

		dash := getConfigMap(t, dashboardBrandingCM)
		portal := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, dash)
		require.NotNil(t, portal)
		assert.Equal(t, "Acme AI Cloud runs on Acme hardware.\nSecond line.", brandingContractOf(t, dash)["aboutText"],
			"CRLF becomes LF and trailing whitespace is dropped")
		assert.NotContains(t, brandingContractOf(t, portal), "aboutText", "the portal has no About dialog")
		assert.NotEqual(t, dashHash, templateHash(t, "rhods-dashboard"), "a new About text restarts the dashboard")
		assert.Equal(t, portalHash, templateHash(t, "maas-portal"), "the portal does not restart")
		assert.Equal(t, "Applied", conditionReason(getDashboard(t), brandingConditionType))

		// A refused About text keeps the last applied brand.
		applied := dash.Data
		setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"aboutText": "bell\a"}), nil)
		reconcile(t, r)
		d := getDashboard(t)
		assert.Equal(t, "InvalidAboutText", conditionReason(d, brandingConditionType))
		assert.Contains(t, conditionMessage(d, brandingConditionType), "aboutText contains a control character other than newline and tab")
		kept := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, kept)
		assert.Equal(t, applied, kept.Data)
		assert.Equal(t, "Invalid", kept.Annotations[brandingStatus])
	})

	t.Run("a hand edit of a generated ConfigMap is put back", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingSettings(t, acmeSettings(), nil)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed"))))
		reconcile(t, r)
		reconcile(t, r)
		before := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, before)
		hash := templateHash(t, "maas-portal")

		edited := before.DeepCopy()
		edited.Data["branding.json"] = `{"name":"Someone Else"}`
		edited.Data["extra.txt"] = "added by hand"
		require.NoError(t, k8sClient.Update(ctx, edited))
		reconcile(t, r)

		after := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, after)
		assert.Equal(t, before.Data, after.Data, "the changed value is put back and the added key removed")
		assert.Equal(t, before.BinaryData, after.BinaryData)
		assert.Equal(t, hash, templateHash(t, "maas-portal"), "putting the ConfigMap back does not restart the portal")
	})
}

// The page reads Applied only once every managed UI serves the brand: each Deployment carries the
// brand's hash and has finished rolling out, as seen by the Deployment controller.
func TestIntegration_BrandingStatusFollowsTheRollout(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r)
	reconcile(t, r)
	version := brandingSettingsVersion(t)

	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Restarting", version, "")
	d := getDashboard(t)
	assert.Equal(t, metav1.ConditionFalse, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "Restarting", conditionReason(d, brandingConditionType))
	assert.Equal(t, "Brand saved; waiting for the dashboard and the MaaS portal to restart with it", conditionMessage(d, brandingConditionType))

	// One UI done is not enough; the condition names the UI still restarting.
	finishRollouts(t, "rhods-dashboard")
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Restarting", version, "")
	assert.Equal(t, "Brand saved; waiting for the MaaS portal to restart with it",
		conditionMessage(getDashboard(t), brandingConditionType))

	finishRollouts(t, "maas-portal")
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
	d = getDashboard(t)
	assert.Equal(t, metav1.ConditionTrue, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "Brand applied to the dashboard and the MaaS portal", conditionMessage(d, brandingConditionType))

	// A restart for another reason, after the brand is live, does not take Applied back.
	dep := &appsv1.Deployment{}
	require.NoError(t, k8sClient.Get(ctx, client.ObjectKey{Name: "rhods-dashboard", Namespace: integrationNamespace}, dep))
	dep.Status.UpdatedReplicas = 0
	dep.Status.AvailableReplicas = 0
	require.NoError(t, k8sClient.Status().Update(ctx, dep))
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
	finishRollouts(t)

	// A new brand: the Deployment controller has not yet seen the new pod template, so the old
	// generation's replica counts do not count as a finished rollout.
	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"productName": "Acme Cloud"}), nil)
	reconcile(t, r)
	newVersion := brandingSettingsVersion(t)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Restarting", newVersion, version)
	require.NoError(t, k8sClient.Get(ctx, client.ObjectKey{Name: "rhods-dashboard", Namespace: integrationNamespace}, dep))
	require.Greater(t, dep.Generation, dep.Status.ObservedGeneration, "the hash patch made a new generation")
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Restarting", newVersion, version)
	finishRollouts(t)
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", newVersion, newVersion)

	// A save that changes no generated content restarts nothing and reads as Applied at once.
	cm := getConfigMap(t, brandingSettingsCM)
	cm.Annotations = map[string]string{"example.com/note": "unrelated"}
	require.NoError(t, k8sClient.Update(ctx, cm))
	reconcile(t, r)
	metaVersion := brandingSettingsVersion(t)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", metaVersion, metaVersion)
}

// When the portal's ConfigMap cannot be written, the dashboard's ConfigMap, which the page reads, is
// not marked Applied for the new settings, even when every UI already runs the brand's content.
func TestIntegration_BrandingPortalApplyFailureIsNotApplied(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r)
	reconcileAndRollOut(t, r)
	appliedVersion := brandingSettingsVersion(t)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", appliedVersion, appliedVersion)

	// Make the portal's ConfigMap impossible to write: same content plus a key the operator removes,
	// on an immutable object.
	portal := getConfigMap(t, portalBrandingCM)
	require.NotNil(t, portal)
	require.NoError(t, k8sClient.Delete(ctx, portal))
	immutable := true
	data := maps.Clone(portal.Data)
	data["extra.txt"] = "added by hand"
	require.NoError(t, k8sClient.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: portalBrandingCM, Namespace: integrationNamespace, Labels: portal.Labels},
		Data:       data,
		BinaryData: portal.BinaryData,
		Immutable:  &immutable,
	}))

	// A new settings version with the same generated content: every UI already serves it.
	cm := getConfigMap(t, brandingSettingsCM)
	cm.Annotations = map[string]string{"example.com/note": "unrelated"}
	require.NoError(t, k8sClient.Update(ctx, cm))
	reconcile(t, r)

	version := brandingSettingsVersion(t)
	dash := getConfigMap(t, dashboardBrandingCM)
	require.NotNil(t, dash)
	assert.Equal(t, "Restarting", dash.Annotations[brandingStatus], "not Applied while the portal apply fails")
	assert.True(t, strings.HasPrefix(dash.Annotations[brandingStatusMessage],
		"Applying the brand failed; the dashboard operator retries: "), "the page shows why: %q", dash.Annotations[brandingStatusMessage])
	assert.Contains(t, dash.Annotations[brandingStatusMessage], portalBrandingCM)
	assert.Equal(t, version, dash.Annotations[brandingStatusVersion])
	assert.Equal(t, appliedVersion, dash.Annotations[brandingSourceVersion], "the live brand is still the one applied before")
	d := getDashboard(t)
	assert.Equal(t, metav1.ConditionFalse, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "ApplyFailed", conditionReason(d, brandingConditionType))
	assert.Contains(t, conditionMessage(d, brandingConditionType), portalBrandingCM)

	// Once the portal's ConfigMap can be written again, the message goes away.
	require.NoError(t, k8sClient.Delete(ctx, getConfigMap(t, portalBrandingCM)))
	reconcile(t, r)
	dash = getConfigMap(t, dashboardBrandingCM)
	assert.Empty(t, dash.Annotations[brandingStatusMessage])
}

// staleDashboardClient returns a fixed copy of the Dashboard, as an informer cache does before it has
// seen the latest status write. Every other read and every write goes to the API server.
type staleDashboardClient struct {
	client.Client
	dashboard *v1alpha1.Dashboard
}

func (c staleDashboardClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if d, ok := obj.(*v1alpha1.Dashboard); ok {
		c.dashboard.DeepCopyInto(d)
		return nil
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

// A new brand is not Applied before its UIs roll out, even when the reconcile reads a Dashboard whose
// BrandingApplied condition is still True from the brand before.
func TestIntegration_BrandingNewBrandWaitsDespiteStaleCondition(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r)
	reconcileAndRollOut(t, r)
	before := getDashboard(t)
	require.Equal(t, metav1.ConditionTrue, conditionStatus(before, brandingConditionType))

	// Brand B: the first reconcile patches the new hashes; the pods have not rolled out.
	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"productName": "Acme Cloud"}), nil)
	reconcile(t, r)
	version := brandingSettingsVersion(t)
	require.Equal(t, "Restarting", getConfigMap(t, dashboardBrandingCM).Annotations[brandingStatus])

	// The next reconcile reads the Dashboard from before, with the brand A condition still True.
	stale := *r
	stale.Client = staleDashboardClient{Client: k8sClient, dashboard: before}
	stale.APIReader = k8sClient
	_, err := stale.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: v1alpha1.DashboardInstanceName}})
	if err != nil {
		t.Logf("reconcile with a stale Dashboard returned %v", err)
	}
	assert.Equal(t, "Restarting", getConfigMap(t, dashboardBrandingCM).Annotations[brandingStatus],
		"brand B is not Applied while the pods still run brand A")

	finishRollouts(t)
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
}

// Brand A is applied, brand B is saved, and brand A is saved again before B's rollout finishes. The
// Deployment then runs a mix of pods, so A is not Applied again until its own rollout finishes.
func TestIntegration_BrandingRevertDuringRolloutWaits(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r)
	reconcileAndRollOut(t, r)
	hashA := templateHash(t, "rhods-dashboard")

	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"productName": "Acme Cloud"}), nil)
	reconcile(t, r)
	require.NotEqual(t, hashA, templateHash(t, "rhods-dashboard"), "brand B is on the template")

	setBrandingSettings(t, acmeSettings(), nil)
	reconcile(t, r)
	version := brandingSettingsVersion(t)
	require.Equal(t, hashA, templateHash(t, "rhods-dashboard"), "brand A is back on the template")
	reconcile(t, r)
	assert.Equal(t, "Restarting", getConfigMap(t, dashboardBrandingCM).Annotations[brandingStatus],
		"brand A is not Applied while the rollout back to it has not finished")

	finishRollouts(t)
	reconcile(t, r)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
}

// failingHashPatchClient fails the merge patch that puts the branding hash on one Deployment.
type failingHashPatchClient struct {
	client.Client
	deployment string
}

func (c failingHashPatchClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if _, ok := obj.(*appsv1.Deployment); ok && obj.GetName() == c.deployment && patch.Type() == types.MergePatchType {
		return errors.New("injected patch failure")
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

// When the dashboard's own hash patch fails, the page still reads why the brand is not applied.
func TestIntegration_BrandingDashboardApplyFailureIsShown(t *testing.T) {
	ctx := context.Background()
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingSettings(t, acmeSettings(), nil)
	require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
	reconcile(t, r)
	reconcileAndRollOut(t, r)
	hashA := templateHash(t, "rhods-dashboard")

	setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"productName": "Acme Cloud"}), nil)
	failing := *r
	failing.Client = failingHashPatchClient{Client: k8sClient, deployment: "rhods-dashboard"}
	failing.APIReader = k8sClient
	for range 2 {
		// A branding failure is retried through a requeue, not returned as an error.
		_, _ = failing.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: v1alpha1.DashboardInstanceName}})
	}
	require.Equal(t, hashA, templateHash(t, "rhods-dashboard"), "the hash patch failed")
	dash := getConfigMap(t, dashboardBrandingCM)
	require.NotNil(t, dash)
	assert.Equal(t, "Restarting", dash.Annotations[brandingStatus])
	assert.True(t, strings.HasPrefix(dash.Annotations[brandingStatusMessage],
		"Applying the brand failed; the dashboard operator retries: "), "the page shows why: %q", dash.Annotations[brandingStatusMessage])
	assert.Contains(t, dash.Annotations[brandingStatusMessage], "rhods-dashboard")
	assert.Equal(t, "ApplyFailed", conditionReason(getDashboard(t), brandingConditionType))

	// Once the patch goes through, the message goes away and the brand is applied after the rollout.
	reconcile(t, r)
	assert.Empty(t, getConfigMap(t, dashboardBrandingCM).Annotations[brandingStatusMessage])
	finishRollouts(t)
	reconcile(t, r)
	version := brandingSettingsVersion(t)
	assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
}

// While a hash patch keeps failing, each retry writes the dashboard's generated ConfigMap with the
// same content, so the write does not start another reconcile at once. The page keeps the message
// until the patch goes through.
func TestIntegration_BrandingRepeatedApplyFailureWritesNothingNew(t *testing.T) {
	for _, failOn := range []string{"rhods-dashboard", "maas-portal"} {
		t.Run(failOn, func(t *testing.T) {
			ctx := context.Background()
			r := newBrandingReconciler(t)
			t.Cleanup(func() { cleanupBranding(t, r) })
			createBrandingSettings(t, acmeSettings(), nil)
			require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed"))))
			reconcile(t, r)
			reconcileAndRollOut(t, r)

			setBrandingSettings(t, withSettings(acmeSettings(), map[string]string{"productName": "Acme Cloud", "portalName": "Acme Portal"}), nil)
			failing := *r
			failing.Client = failingHashPatchClient{Client: k8sClient, deployment: failOn}
			failing.APIReader = k8sClient
			request := ctrl.Request{NamespacedName: types.NamespacedName{Name: v1alpha1.DashboardInstanceName}}
			_, _ = failing.Reconcile(ctx, request)
			for i := range 3 {
				before := getConfigMap(t, dashboardBrandingCM).ResourceVersion
				portalBefore := getConfigMap(t, portalBrandingCM).ResourceVersion
				_, _ = failing.Reconcile(ctx, request)
				assert.Equal(t, before, getConfigMap(t, dashboardBrandingCM).ResourceVersion, "failing reconcile %d wrote new content", i+2)
				assert.Equal(t, portalBefore, getConfigMap(t, portalBrandingCM).ResourceVersion, "failing reconcile %d wrote new portal content", i+2)
			}
			dash := getConfigMap(t, dashboardBrandingCM)
			assert.Equal(t, "Restarting", dash.Annotations[brandingStatus])
			assert.True(t, strings.HasPrefix(dash.Annotations[brandingStatusMessage],
				"Applying the brand failed; the dashboard operator retries: "), "the page shows why: %q", dash.Annotations[brandingStatusMessage])
			assert.Contains(t, dash.Annotations[brandingStatusMessage], failOn)

			reconcile(t, r)
			assert.Empty(t, getConfigMap(t, dashboardBrandingCM).Annotations[brandingStatusMessage])
			finishRollouts(t)
			reconcile(t, r)
			version := brandingSettingsVersion(t)
			assertBrandingStatus(t, getConfigMap(t, dashboardBrandingCM), "Applied", version, version)
		})
	}
}
