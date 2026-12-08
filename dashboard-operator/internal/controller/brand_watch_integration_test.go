//go:build integration

package controller_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/opendatahub-io/odh-platform-utilities/api/common"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
	ctrlpkg "github.com/opendatahub-io/odh-dashboard/dashboard-operator/internal/controller"
)

// TestIntegration_BrandConfigMapDeleteEnqueuesDashboard proves through SetupWithManager that
// deleting the brand ConfigMap enqueues the Dashboard, and that creating or editing it does not.
func TestIntegration_BrandConfigMapDeleteEnqueuesDashboard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	requests := make(chan ctrl.Request, 32)
	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme:                 k8sClient.Scheme(),
		NewCache:               ctrlpkg.NewManagerCache(integrationNamespace),
		Controller:             controllerconfig.Controller{SkipNameValidation: ptr.To(true)},
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
	})
	require.NoError(t, err)
	for _, object := range []client.Object{
		&v1alpha1.Dashboard{}, &appsv1.Deployment{}, &corev1.Service{},
		&corev1.ServiceAccount{}, &policyv1.PodDisruptionBudget{},
	} {
		_, err = mgr.GetCache().GetInformer(ctx, object)
		require.NoErrorf(t, err, "registering informer for %T", object)
	}
	options := ctrlpkg.Options{
		Platform:              cluster.OpenDataHub,
		Namespace:             integrationNamespace,
		ApplicationsNamespace: integrationNamespace,
	}
	ctrlpkg.SetReconcileObserver(&options, func(req ctrl.Request) {
		select {
		case requests <- req:
		default:
		}
	}, true)
	require.NoError(t, ctrlpkg.SetupWithManager(mgr, options))

	managerErr := make(chan error, 1)
	go func() { managerErr <- mgr.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-managerErr)
	})

	dashboard := newDashboard(v1alpha1.DashboardSpec{
		ManagementSpec: common.ManagementSpec{ManagementState: "Removed"},
	})
	require.NoError(t, k8sClient.Create(ctx, dashboard))
	t.Cleanup(func() { deleteIgnoreNotFound(t, dashboard) })
	waitForDashboardRequest(t, requests)
	settleDashboardRequests(requests)

	brand := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: defaultBrandConfigMap, Namespace: integrationNamespace,
		Labels: map[string]string{brandMarkerLabel: "default"},
	}}
	deleteIgnoreNotFound(t, brand)
	settleDashboardRequests(requests)
	require.NoError(t, k8sClient.Create(ctx, brand))
	t.Cleanup(func() { deleteIgnoreNotFound(t, brand) })
	assertNoDashboardRequest(t, requests)

	brand.Data = map[string]string{"productName": "Acme AI"}
	require.NoError(t, k8sClient.Update(ctx, brand))
	assertNoDashboardRequest(t, requests)

	require.NoError(t, k8sClient.Delete(ctx, brand))
	waitForDashboardRequest(t, requests)
}
