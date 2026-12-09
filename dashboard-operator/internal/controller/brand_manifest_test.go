package controller

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/opendatahub-io/odh-platform-utilities/pkg/render/kustomize"
)

// The dashboard's core-bff reads the brand live: it gets --branding-ui=dashboard,
// and no manifest ships a brand ConfigMap that would overwrite the admin's.
func TestRenderDashboardManifests_BrandingIsLiveRead(t *testing.T) {
	for _, overlay := range []string{"odh", "rhoai"} {
		t.Run(overlay, func(t *testing.T) {
			rendered, err := kustomize.NewEngine().Render(filepath.Join("..", "..", "..", "manifests", overlay), kustomize.WithNamespace("dashboard-test"))
			require.NoError(t, err)
			coreBFFs := 0
			for i := range rendered {
				resource := &rendered[i]
				assert.NotEqual(t, brandConfigMapName, resource.GetName(), "no manifest may carry the brand ConfigMap")
				if resource.GetKind() != "Deployment" {
					continue
				}
				deployment := &appsv1.Deployment{}
				require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, deployment))
				for _, container := range deployment.Spec.Template.Spec.Containers {
					if container.Name != "core-bff" {
						continue
					}
					coreBFFs++
					assert.Contains(t, container.Args, "--branding-ui=dashboard")
					assert.NotContains(t, container.Args, "--enable-branding-admin-api", "core-bff has no such flag and does not start with an unknown flag")
				}
			}
			assert.Equal(t, 1, coreBFFs, "one dashboard core-bff container")
		})
	}
}
