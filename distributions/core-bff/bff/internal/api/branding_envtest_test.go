package api

// RHAISTRAT-3163 POC — runs brand read flows on a real API server (envtest):
// metadata-only version lookup, full ConfigMap read, and loader reflecting edits without restart.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

func TestBrandReadPathOnARealAPIServer(t *testing.T) {
	ctx := context.Background()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "brands-"}}
	ns, err := testSAClientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = testSAClientset.CoreV1().Namespaces().Delete(context.Background(), ns.Name, metav1.DeleteOptions{})
	})

	repos := repositories.NewRepositories(repositories.RepositoriesConfig{
		Platform: config.PlatformOpenShift, PlatformConfirmed: true, SAClientset: testSAClientset,
		Namespace: "apps-namespace-not-used", BrandingNamespace: ns.Name,
	})
	store := repos.BrandingSettings

	version, err := store.Version(ctx, branding.DefaultBrand)
	require.NoError(t, err)
	assert.Empty(t, version, "no ConfigMap yet")

	cms := testSAClientset.CoreV1().ConfigMaps(ns.Name)
	cm, err := cms.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dashboard-brand-default", Labels: map[string]string{branding.BrandLabel: "default"}},
		Data:       map[string]string{branding.KeyProductName: "Acme AI Cloud"},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	version, err = store.Version(ctx, branding.DefaultBrand)
	require.NoError(t, err)
	assert.Equal(t, cm.ResourceVersion, version, "the metadata-only read returns the resourceVersion")

	app := newTestApp(func(a *App) {
		a.config.BrandingUI = string(branding.UIDashboard)
		a.config.StaticAssetsDir = t.TempDir()
		a.repositories = repos
	})
	require.NoError(t, app.initBranding())
	t.Cleanup(app.stopBranding)
	v := app.brands.current()
	require.NotNil(t, v.brand, "the first read happens before NewApp returns")
	assert.Equal(t, "Acme AI Cloud", v.brand.Name)
	assert.Equal(t, cm.ResourceVersion, v.version)

	cm.Data[branding.KeyProductName] = "Acme Next"
	cm, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	require.NoError(t, err)
	app.brands.poll(ctx)
	v = app.brands.current()
	assert.Equal(t, "Acme Next", v.brand.Name, "a change is served on the next poll, without a restart")
	assert.Equal(t, models.BrandingStateLive, app.brands.status(cm.ResourceVersion, false).State)

	cm.Data = nil
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	require.NoError(t, err)
	app.brands.poll(ctx)
	assert.Nil(t, app.brands.current().brand, "an emptied ConfigMap is the default page")
}
