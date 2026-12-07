package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/render/kustomize"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
)

// Portal brand Role and RoleBinding objects are emitted in the applications
// namespace, whereas subscription grants are routed into operator namespaces instead.
func TestRenderMaaSPortalBundle_BrandGrantInApplicationsNamespace(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join("..", "..", "..", "manifests", "distributions", maasPortalName)
	require.NoError(t, os.CopyFS(filepath.Join(base, "distributions", maasPortalName), os.DirFS(source)))
	cli := fake.NewClientBuilder().WithScheme(maasPortalScheme(t)).WithObjects(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "redhat-ods-operator"}},
	).Build()
	r := &DashboardReconciler{Client: cli, ManifestsBasePath: base, ApplicationsNamespace: "apps-ns", Namespace: "redhat-ods-operator", Platform: cluster.SelfManagedRhoai}

	rendered, err := r.renderMaaSPortalBundle(context.Background(), &v1alpha1.Dashboard{})
	require.NoError(t, err)

	var role *rbacv1.Role
	var binding *rbacv1.RoleBinding
	for i := range rendered {
		if rendered[i].GetName() != maasPortalDashboardBrandResourceName {
			continue
		}
		switch rendered[i].GetKind() {
		case "Role":
			require.Nil(t, role, "one brand Role")
			role = &rbacv1.Role{}
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(rendered[i].Object, role))
		case "RoleBinding":
			require.Nil(t, binding, "one brand RoleBinding")
			binding = &rbacv1.RoleBinding{}
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(rendered[i].Object, binding))
		}
	}
	require.NotNil(t, role)
	require.NotNil(t, binding)
	assert.Equal(t, r.brandNamespace(), role.Namespace)
	assert.Equal(t, maasPortalPartOf, role.Labels[labels.PlatformPartOf], "portal removal selects on this label")
	assert.Equal(t, []rbacv1.PolicyRule{{
		APIGroups:     []string{""},
		Resources:     []string{"configmaps"},
		ResourceNames: []string{brandConfigMapName(defaultBrandName)},
		Verbs:         []string{"get"},
	}}, role.Rules)
	assert.Equal(t, r.brandNamespace(), binding.Namespace)
	assert.Equal(t, rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: maasPortalDashboardBrandResourceName}, binding.RoleRef)
	assert.Equal(t, []rbacv1.Subject{{Kind: "ServiceAccount", Name: maasPortalDeploymentName, Namespace: "apps-ns"}}, binding.Subjects)
}

// The dashboard's core-bff reads the brand live: it gets --branding-ui=dashboard,
// no branding mount, and no manifest ships a brand ConfigMap that would
// overwrite the admin's.
func TestRenderDashboardManifests_BrandingIsLiveRead(t *testing.T) {
	for _, overlay := range []string{"odh", "rhoai"} {
		t.Run(overlay, func(t *testing.T) {
			rendered, err := kustomize.NewEngine().Render(filepath.Join("..", "..", "..", "manifests", overlay), kustomize.WithNamespace("dashboard-test"))
			require.NoError(t, err)
			coreBFFs := 0
			for i := range rendered {
				resource := &rendered[i]
				assert.NotEqual(t, brandConfigMapName(defaultBrandName), resource.GetName(), "no manifest may carry the brand ConfigMap")
				if resource.GetKind() != "Deployment" {
					continue
				}
				deployment := &appsv1.Deployment{}
				require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, deployment))
				for _, volume := range deployment.Spec.Template.Spec.Volumes {
					assert.NotContains(t, volume.Name, "branding")
				}
				for _, container := range deployment.Spec.Template.Spec.Containers {
					if container.Name != "core-bff" {
						continue
					}
					coreBFFs++
					assert.Contains(t, container.Args, "--branding-ui=dashboard")
					assert.Contains(t, container.Args, "--enable-branding-admin-api")
					for _, arg := range container.Args {
						assert.NotContains(t, arg, "--branding-dir")
					}
					for _, mount := range container.VolumeMounts {
						assert.NotContains(t, mount.MountPath, "branding")
					}
				}
			}
			assert.Equal(t, 1, coreBFFs, "one dashboard core-bff container")
		})
	}
}
