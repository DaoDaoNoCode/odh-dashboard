package k8mocks

import (
	"context"
	"fmt"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sclient "k8s.io/client-go/kubernetes"
)

// createBrandConfigMap creates the empty default brand ConfigMap in ns, as the dashboard
// operator does on a cluster (RHAISTRAT-3163 POC).
func createBrandConfigMap(ctx context.Context, k8sClient k8sclient.Interface, ns string) error {
	_, err := k8sClient.CoreV1().ConfigMaps(ns).Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      branding.ConfigMapName(branding.DefaultBrand),
			Namespace: ns,
			Labels:    map[string]string{branding.BrandLabel: branding.DefaultBrand},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create the brand ConfigMap: %w", err)
	}
	return nil
}
