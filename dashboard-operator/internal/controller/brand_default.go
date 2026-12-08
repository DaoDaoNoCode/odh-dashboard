package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
)

const (
	// core-bff loads defaultBrandName; cluster admins maintain branding through its ConfigMap.
	defaultBrandName = "default"
	// brandLabel is set on brand ConfigMaps; the label value names the brand.
	brandLabel = "dashboard.opendatahub.io/brand"
	// maasPortalDashboardBrandResourceName is the portal Role and
	// RoleBinding object name for get permission on the default brand ConfigMap.
	maasPortalDashboardBrandResourceName = "maas-portal-dashboard-brand"
)

// brandConfigMapName returns the ConfigMap that holds the named brand.
func brandConfigMapName(brand string) string {
	return "dashboard-brand-" + brand
}

// brandNamespace returns the namespace that holds the brand ConfigMaps. It is
// the applications namespace; the operator never creates it. Everything that
// targets a brand ConfigMap (create-if-absent and the portal's read grant)
// uses this function.
func (r *DashboardReconciler) brandNamespace() string {
	return r.ApplicationsNamespace
}

// setMaaSPortalBrandNamespace places the portal's brand Role and RoleBinding in
// the brand namespace. The RoleBinding subject stays the portal service account
// in the applications namespace.
func setMaaSPortalBrandNamespace(resources []unstructured.Unstructured, namespace string) {
	for i := range resources {
		kind := resources[i].GetKind()
		if (kind == "Role" || kind == "RoleBinding") && resources[i].GetName() == maasPortalDashboardBrandResourceName {
			resources[i].SetNamespace(namespace)
		}
	}
}

// ensureDefaultBrandConfigMap adds the default brand ConfigMap with empty data if absent.
// Empty data preserves the built-in appearance. After the resource exists, admins
// control it: this operator does not change data, labels, or annotations.
// It has no owner reference and no part-of label, so neither setting the dashboard
// to Removed nor deleting the Dashboard custom resource deletes it.
func (r *DashboardReconciler) ensureDefaultBrandConfigMap(ctx context.Context) error {
	name := brandConfigMapName(defaultBrandName)
	namespace := r.brandNamespace()
	err := r.apiReader().Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &corev1.ConfigMap{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("getting brand ConfigMap %s: %w", name, err)
	}
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
		Labels:    map[string]string{brandLabel: defaultBrandName},
	}}
	if err := r.Create(ctx, configMap); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating brand ConfigMap %s: %w", name, err)
	}
	return nil
}

// reconcileDefaultBrand maintains the default brand ConfigMap; on error it returns a
// requeue delay. Those errors are logged and do not abort the reconcile loop.
func (r *DashboardReconciler) reconcileDefaultBrand(ctx context.Context) time.Duration {
	if err := r.ensureDefaultBrandConfigMap(ctx); err != nil {
		log.FromContext(ctx).Error(err, "Failed to ensure the default brand ConfigMap")
		return maasPortalRetryInterval
	}
	return 0
}

// deleteLabeledMaaSPortalBrandRBACResources deletes the portal's brand Role and
// RoleBinding in the brand namespace. The brand ConfigMap itself stays.
func (r *DashboardReconciler) deleteLabeledMaaSPortalBrandRBACResources(ctx context.Context) error {
	var errs []error
	for _, list := range []client.ObjectList{&rbacv1.RoleList{}, &rbacv1.RoleBindingList{}} {
		if err := r.List(ctx, list, client.InNamespace(r.brandNamespace()), client.MatchingLabels{labels.PlatformPartOf: maasPortalPartOf}); err != nil {
			errs = append(errs, fmt.Errorf("listing MaaS Portal brand RBAC: %w", err))
			continue
		}
		for _, resource := range extractItems(list) {
			if resource.GetName() == maasPortalDashboardBrandResourceName {
				errs = append(errs, r.deleteMaaSPortalObjects(ctx, resource))
			}
		}
	}
	return errors.Join(errs...)
}

// addBrandConfigMapWatch enqueues the Dashboard when the default brand ConfigMap is deleted, so
// create-if-absent puts the empty one back at once instead of at some later reconcile. The cache
// holds only that one ConfigMap, by name. Only deletes count: the operator never reconciles the
// ConfigMap's data, so saves and edits need no reconcile.
func addBrandConfigMapWatch(mgr ctrl.Manager, controllerBuilder *builder.Builder, r *DashboardReconciler) error {
	brandCache, err := newSelectedConfigMapCache(mgr, r.brandNamespace(), nil,
		fields.OneTermEqualSelector("metadata.name", brandConfigMapName(defaultBrandName)))
	if err != nil {
		return fmt.Errorf("creating brand ConfigMap cache: %w", err)
	}
	controllerBuilder.WatchesRawSource(source.Kind(
		brandCache,
		&corev1.ConfigMap{},
		handler.TypedEnqueueRequestsFromMapFunc(func(context.Context, *corev1.ConfigMap) []reconcile.Request {
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: v1alpha1.DashboardInstanceName}}}
		}),
		brandConfigMapDeletedPredicate(),
	))
	return nil
}

// brandConfigMapDeletedPredicate passes only delete events of the brand ConfigMap.
func brandConfigMapDeletedPredicate() predicate.TypedPredicate[*corev1.ConfigMap] {
	return predicate.TypedFuncs[*corev1.ConfigMap]{
		CreateFunc:  func(event.TypedCreateEvent[*corev1.ConfigMap]) bool { return false },
		UpdateFunc:  func(event.TypedUpdateEvent[*corev1.ConfigMap]) bool { return false },
		DeleteFunc:  func(event.TypedDeleteEvent[*corev1.ConfigMap]) bool { return true },
		GenericFunc: func(event.TypedGenericEvent[*corev1.ConfigMap]) bool { return false },
	}
}
