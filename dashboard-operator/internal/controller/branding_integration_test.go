//go:build integration

package controller_test

// RHAISTRAT-3163 POC: drives spec.branding through a full stack check against a live API server.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/odh-platform-utilities/api/common"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
	ctrlpkg "github.com/opendatahub-io/odh-dashboard/dashboard-operator/internal/controller"
)

const (
	brandingAssetsName      = "acme-brand-files"
	dashboardBrandingCM     = "dashboard-branding"
	portalBrandingCM        = "maas-portal-branding"
	brandingHashAnnotation  = "dashboard.opendatahub.io/branding-hash"
	brandingConditionType   = "BrandingApplied"
	brandingTestLogoSVG     = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`
	brandingTestPortalSVG   = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><circle r="5" cx="5" cy="5"/></svg>`
	brandingTestScriptedSVG = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
)

// writeDashboardDeploymentFixture lays down a minimal RHOAI dashboard Deployment in the manifest layout
// so integration tests can observe the default dashboard branding hash.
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

func brandingDashboardSpec(core, portal string, branding *v1alpha1.BrandingSpec) v1alpha1.DashboardSpec {
	return v1alpha1.DashboardSpec{
		ManagementSpec: common.ManagementSpec{ManagementState: common.ManagementState(core)},
		Gateway:        &v1alpha1.GatewaySpec{Domain: "test.example.com"},
		Modules:        disableAllModulesExcept("maas", "genAi"),
		MaaSPortal:     &v1alpha1.MaaSPortalSpec{ManagementState: portal},
		Branding:       branding,
	}
}

func acmeBranding() *v1alpha1.BrandingSpec {
	return &v1alpha1.BrandingSpec{
		ProductName: "Acme AI Cloud",
		PortalName:  "Acme Model Portal",
		Assets: &v1alpha1.BrandingAssets{
			ConfigMapName:   brandingAssetsName,
			LogoLight:       "logo.svg",
			PortalLogoLight: "portal.svg",
			Favicon:         "logo.svg",
			PortalFavicon:   "portal.svg",
		},
	}
}

func createBrandingAssets(t *testing.T, labeled bool, files map[string]string) {
	t.Helper()
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: brandingAssetsName, Namespace: integrationNamespace},
		Data:       files,
	}
	if labeled {
		cm.Labels = map[string]string{"dashboard.opendatahub.io/branding-assets": "true"}
	}
	require.NoError(t, k8sClient.Create(context.Background(), cm))
}

func updateBrandingAssets(t *testing.T, files map[string]string) {
	t.Helper()
	cm := getConfigMap(t, brandingAssetsName)
	require.NotNil(t, cm)
	cm.Data = files
	require.NoError(t, k8sClient.Update(context.Background(), cm))
}

func cleanupBranding(t *testing.T, r *ctrlpkg.DashboardReconciler) {
	t.Helper()
	deleteDashboard(t)
	cleanupMaaSPortalResources(t, r)
	cleanupModuleResources(t)
	for _, name := range []string{brandingAssetsName, dashboardBrandingCM, portalBrandingCM} {
		_ = k8sClient.Delete(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: integrationNamespace}})
	}
	finishForegroundDeletions(t)
}

// finishForegroundDeletions drains foreground deletes that teardown kicks off on
// Deployments. envtest has no garbage collector, so otherwise a Deployment from an earlier test
// remains in terminating state and the following test cannot recreate it.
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

func setBranding(t *testing.T, branding *v1alpha1.BrandingSpec) {
	t.Helper()
	d := getDashboard(t)
	d.Spec.Branding = branding
	require.NoError(t, k8sClient.Update(context.Background(), d))
}

func setStates(t *testing.T, core, portal string) {
	t.Helper()
	d := getDashboard(t)
	d.Spec.ManagementState = common.ManagementState(core)
	d.Spec.MaaSPortal = &v1alpha1.MaaSPortalSpec{ManagementState: portal}
	require.NoError(t, k8sClient.Update(context.Background(), d))
}

// Exercises portal-only mode: apply branding, update it, then strip it while core is Removed and portal is Managed.
func TestIntegration_BrandingPortalOnlyLifecycle(t *testing.T) {
	r := newBrandingReconciler(t)
	t.Cleanup(func() { cleanupBranding(t, r) })
	createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
	require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Removed", "Managed", acmeBranding()))))

	reconcile(t, r)
	reconcile(t, r)

	// After the first reconcile, branding ought to land cleanly.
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
	d := getDashboard(t)
	assert.Equal(t, metav1.ConditionTrue, conditionStatus(d, brandingConditionType))
	assert.Equal(t, "Applied", conditionReason(d, brandingConditionType))
	assert.Equal(t, "Brand applied to the MaaS portal", conditionMessage(d, brandingConditionType))

	// When the spec is unchanged, another reconcile should leave the hash alone and skip rollout.
	reconcile(t, r)
	assert.Equal(t, firstHash, templateHash(t, "maas-portal"))

	// Tweak the portal name the UI displays.
	changed := acmeBranding()
	changed.PortalName = "Acme Inference Portal"
	setBranding(t, changed)
	reconcile(t, r)
	assert.Equal(t, "Acme Inference Portal", brandingContractOf(t, getConfigMap(t, portalBrandingCM))["name"])
	secondHash := templateHash(t, "maas-portal")
	assert.NotEqual(t, firstHash, secondHash, "a changed brand restarts the portal")

	// Swap entries inside the operator-managed assets ConfigMap.
	updateBrandingAssets(t, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestLogoSVG})
	reconcile(t, r)
	assert.NotEqual(t, secondHash, templateHash(t, "maas-portal"), "a changed file restarts the portal")

	// Drop branding from the Dashboard CR spec.
	setBranding(t, nil)
	reconcile(t, r)
	assert.Nil(t, getConfigMap(t, portalBrandingCM))
	assert.Empty(t, templateHash(t, "maas-portal"), "removing the brand drops the hash, which restarts the portal")
	assert.Empty(t, conditionStatus(getDashboard(t), brandingConditionType), "no condition without a brand")
}

// Bad branding: creation may be rejected at admission, or reconcile may error while prior-good resources stick around.
func TestIntegration_BrandingInvalidInput(t *testing.T) {
	ctx := context.Background()

	t.Run("schema rules", func(t *testing.T) {
		cases := map[string]*v1alpha1.BrandingSpec{
			"markup in the name":  {ProductName: "<b>Acme</b>"},
			"blank name":          {ProductName: "   "},
			"name too long":       {ProductName: "Acme Acme Acme Acme Acme Acme Acme Acme Acme Acme Acme Acme Acme Acme"},
			"dark without light":  {ProductName: "Acme", Assets: &v1alpha1.BrandingAssets{ConfigMapName: "x", LogoDark: "d.svg"}},
			"portal dark only":    {ProductName: "Acme", Assets: &v1alpha1.BrandingAssets{ConfigMapName: "x", PortalLogoDark: "d.svg"}},
			"unsupported type":    {ProductName: "Acme", Assets: &v1alpha1.BrandingAssets{ConfigMapName: "x", LogoLight: "logo.gif"}},
			"portal favicon type": {ProductName: "Acme", Assets: &v1alpha1.BrandingAssets{ConfigMapName: "x", PortalFavicon: "icon.gif"}},
			"bad ConfigMap name":  {ProductName: "Acme", Assets: &v1alpha1.BrandingAssets{ConfigMapName: "Not_Valid"}},
		}
		for name, branding := range cases {
			t.Run(name, func(t *testing.T) {
				err := k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed", branding)))
				if err == nil {
					deleteDashboard(t)
				}
				assert.True(t, apierrors.IsInvalid(err), "the API server refuses the Dashboard as invalid, got %v", err)
			})
		}
	})

	t.Run("refused by the operator, last brand kept", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed", acmeBranding()))))
		reconcile(t, r) // first pass wires in the finalizer

		// The branding assets ConfigMap does not exist yet.
		reconcile(t, r)
		d := getDashboard(t)
		assert.Equal(t, metav1.ConditionFalse, conditionStatus(d, brandingConditionType))
		assert.Equal(t, "AssetsConfigMapNotFound", conditionReason(d, brandingConditionType))
		assert.Nil(t, getConfigMap(t, portalBrandingCM))
		// Under envtest, Ready remains False since portal pods never report ready; branding is unrelated to that.
		assert.NotEqual(t, "AssetsConfigMapNotFound", conditionReason(d, "Ready"), "a refused brand does not feed Ready")

		// Asset ConfigMaps missing the branding label sit outside the watch that tracks edits.
		createBrandingAssets(t, false, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
		reconcile(t, r)
		assert.Equal(t, "AssetsConfigMapNotLabeled", conditionReason(getDashboard(t), brandingConditionType))

		// After labeling, reconcile is expected to pass and produce portal branding.
		cm := getConfigMap(t, brandingAssetsName)
		cm.Labels = map[string]string{"dashboard.opendatahub.io/branding-assets": "true"}
		require.NoError(t, k8sClient.Update(ctx, cm))
		reconcile(t, r)
		require.NotNil(t, getConfigMap(t, portalBrandingCM))
		goodHash := templateHash(t, "maas-portal")
		require.NotEmpty(t, goodHash)

		// Payloads with inline script get rejected; emitted ConfigMaps and deployment hashes remain on the last good revision.
		updateBrandingAssets(t, map[string]string{"logo.svg": brandingTestScriptedSVG, "portal.svg": brandingTestPortalSVG})
		reconcile(t, r)
		assert.Equal(t, "AssetInvalid", conditionReason(getDashboard(t), brandingConditionType))
		kept := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, kept)
		assert.Equal(t, brandingTestPortalSVG, string(kept.BinaryData["logo-light.svg"]))
		assert.Equal(t, goodHash, templateHash(t, "maas-portal"), "a bad product logo refuses the whole brand, the portal's too")

		// The assets ConfigMap omits a mandatory key.
		updateBrandingAssets(t, map[string]string{"logo.svg": brandingTestLogoSVG})
		reconcile(t, r)
		assert.Equal(t, "AssetKeyMissing", conditionReason(getDashboard(t), brandingConditionType))
	})
}

// Every combination of core and portal management state, plus moves where
// one side is Removed while the other keeps running.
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
			createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
			require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec(tt.core, tt.portal, acmeBranding()))))
			reconcile(t, r)
			reconcile(t, r)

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
			}
			if portal != nil {
				assert.Equal(t, "maas-portal", portal.Labels[labels.PlatformPartOf])
				assert.NotEmpty(t, templateHash(t, "maas-portal"))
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
		createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed", acmeBranding()))))
		reconcile(t, r)
		reconcile(t, r)
		dashBefore := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashBefore)
		dashHash := templateHash(t, "rhods-dashboard")
		portalHash := templateHash(t, "maas-portal")
		require.NotEmpty(t, dashHash)
		require.NotEqual(t, dashHash, portalHash, "each UI has its own hash")

		// Adjust portal name and portal logo file together: expect a rollout on the portal workload only.
		changed := acmeBranding()
		changed.PortalName = "Acme Inference Portal"
		setBranding(t, changed)
		updateBrandingAssets(t, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestLogoSVG})
		reconcile(t, r)
		assert.NotEqual(t, portalHash, templateHash(t, "maas-portal"), "the portal restarts")
		assert.Equal(t, dashHash, templateHash(t, "rhods-dashboard"), "the dashboard does not restart")
		dashAfter := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashAfter)
		assert.Equal(t, dashBefore.Data, dashAfter.Data, "the dashboard's branding.json is unchanged")
		assert.Equal(t, dashBefore.BinaryData, dashAfter.BinaryData, "the dashboard's files are unchanged")

		// Product name touches dashboard branding alone, so only rhods-dashboard should recycle.
		portalHash = templateHash(t, "maas-portal")
		changed.ProductName = "Acme Cloud"
		setBranding(t, changed)
		reconcile(t, r)
		assert.NotEqual(t, dashHash, templateHash(t, "rhods-dashboard"), "the dashboard restarts")
		assert.Equal(t, portalHash, templateHash(t, "maas-portal"), "the portal does not restart")
	})

	t.Run("standard Managed to Removed while the portal stays", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed", acmeBranding()))))
		reconcile(t, r)
		reconcile(t, r)
		require.NotNil(t, getConfigMap(t, dashboardBrandingCM))
		before := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, before)

		setStates(t, "Removed", "Managed")
		reconcile(t, r)
		reconcile(t, r)
		assert.Nil(t, getConfigMap(t, dashboardBrandingCM), "the standard teardown removes the dashboard's brand")
		after := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, after, "the portal's brand survives the standard teardown")
		assert.Equal(t, before.UID, after.UID, "same object, not deleted and recreated")
		assert.NotNil(t, getDashboard(t).Spec.Branding, "spec.branding is kept")
	})

	t.Run("portal Managed to Removed while the standard dashboard stays", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG})
		require.NoError(t, k8sClient.Create(context.Background(), newDashboard(brandingDashboardSpec("Managed", "Managed", acmeBranding()))))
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
}

func conditionMessage(dashboard *v1alpha1.Dashboard, conditionType string) string {
	for i := range dashboard.Status.Conditions {
		if dashboard.Status.Conditions[i].Type == conditionType {
			return dashboard.Status.Conditions[i].Message
		}
	}
	return ""
}

// Odd paths: rejected branding during UI enable/disable, portal defaulting behavior, and manual ConfigMap drift.
func TestIntegration_BrandingEdgeCases(t *testing.T) {
	ctx := context.Background()
	goodFiles := map[string]string{"logo.svg": brandingTestLogoSVG, "portal.svg": brandingTestPortalSVG}
	badFiles := map[string]string{"logo.svg": brandingTestScriptedSVG, "portal.svg": brandingTestPortalSVG}

	t.Run("refused while a UI is turned on: the new UI stays unbranded", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingAssets(t, true, goodFiles)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed", acmeBranding()))))
		reconcile(t, r)
		reconcile(t, r)
		portalBefore := getConfigMap(t, portalBrandingCM)
		require.NotNil(t, portalBefore)
		portalHash := templateHash(t, "maas-portal")

		updateBrandingAssets(t, badFiles)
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
		createBrandingAssets(t, true, goodFiles)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed", acmeBranding()))))
		reconcile(t, r)
		reconcile(t, r)
		dashBefore := getConfigMap(t, dashboardBrandingCM)
		require.NotNil(t, dashBefore)
		require.NotNil(t, getConfigMap(t, portalBrandingCM))

		updateBrandingAssets(t, badFiles)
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
		createBrandingAssets(t, true, map[string]string{"logo.svg": brandingTestLogoSVG, "dark.svg": brandingTestPortalSVG})
		spec := &v1alpha1.BrandingSpec{
			ProductName: "Acme AI Cloud",
			PortalName:  "   ",
			Assets: &v1alpha1.BrandingAssets{
				ConfigMapName: brandingAssetsName,
				LogoLight:     "logo.svg",
				LogoDark:      "dark.svg",
				Favicon:       "logo.svg",
			},
		}
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Managed", "Managed", spec))))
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

	t.Run("a hand edit of a generated ConfigMap is put back", func(t *testing.T) {
		r := newBrandingReconciler(t)
		t.Cleanup(func() { cleanupBranding(t, r) })
		createBrandingAssets(t, true, goodFiles)
		require.NoError(t, k8sClient.Create(ctx, newDashboard(brandingDashboardSpec("Removed", "Managed", acmeBranding()))))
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
