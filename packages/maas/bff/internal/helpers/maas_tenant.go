package helper

import (
	"context"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/opendatahub-io/maas-library/bff/internal/config"
	"github.com/opendatahub-io/maas-library/bff/internal/models"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	clientRest "k8s.io/client-go/rest"
)

// PortalTenantHeader names the tenant whose maas-api should serve the request.
//
// PROTOTYPE: this header is a prototype choice for a cluster test. The tenant
// gateway HTTPRoute sets (overwrites) it. How a tenant reaches this backend is
// not decided; do not build on this header.
const PortalTenantHeader = "x-odh-portal-tenant"

const (
	// DefaultTenantName is what the default tenant's maas-api advertises on /v1/tenants.
	DefaultTenantName = "models-as-a-service"

	// TenantMaasApiCacheTTL limits how long a looked-up tenant maas-api URL stays valid in cache.
	TenantMaasApiCacheTTL = 60 * time.Second
)

// PortalTenantFromHeader reads the tenant from PortalTenantHeader.
// Missing, blank, or default-tenant values yield ""; invalid RFC 1123 labels yield an error.
func PortalTenantFromHeader(h http.Header) (string, error) {
	tenant := strings.TrimSpace(h.Get(PortalTenantHeader))
	if tenant == "" || tenant == DefaultTenantName {
		return "", nil
	}
	if errs := validation.IsDNS1123Label(tenant); len(errs) > 0 {
		return "", fmt.Errorf("invalid %s header: %s", PortalTenantHeader, strings.Join(errs, "; "))
	}
	return tenant, nil
}

// TenantMaasApiInternalURL forms the in-cluster Service URL for a tenant maas-api other than the default.
func TenantMaasApiInternalURL(tenant, namespace string) string {
	return fmt.Sprintf("https://%s-%s.%s.svc.cluster.local:%d", maasAPIServiceName, tenant, namespace, maasAPIServicePort)
}

// MaasApiURLForTenant derives the passthrough MaaS API base URL for a given tenant name.
func MaasApiURLForTenant(resp models.TenantsResponse, tenant string) (string, error) {
	var matched *models.TenantInfo
	for i := range resp.Tenants {
		if resp.Tenants[i].Name == tenant {
			matched = &resp.Tenants[i]
			break
		}
	}
	if matched == nil {
		return "", fmt.Errorf("maas-api /v1/tenants did not return tenant %q", tenant)
	}

	externalURL := strings.TrimSpace(matched.Gateway.ExternalURL)
	if externalURL == "" {
		return "", fmt.Errorf("maas-api /v1/tenants returned empty gateway.externalUrl for tenant %q", tenant)
	}

	maasApiURL, err := url.JoinPath(externalURL, "maas-api")
	if err != nil {
		return "", fmt.Errorf("build MaaS API URL from externalUrl %q: %w", externalURL, err)
	}
	return maasApiURL, nil
}

// TenantLookupTargetFunc supplies a tenant's internal maas-api URL plus the bearer token
// needed for /v1/tenants. In production that is the in-cluster ServiceAccount; tests can
// substitute their own implementation.
type TenantLookupTargetFunc func(ctx context.Context, tenant string) (internalURL, token string, err error)

type tenantMaasApiEntry struct {
	url     string
	expires time.Time
}

// TenantMaasApiResolver resolves and caches MaaS API base URLs for tenants other than the default.
// Lookup failures are excluded from the cache. Multiple goroutines may call it safely.
type TenantMaasApiResolver struct {
	cfg          config.EnvConfig
	logger       *slog.Logger
	rootCAs      *x509.CertPool
	ttl          time.Duration
	now          func() time.Time
	lookupTarget TenantLookupTargetFunc

	mu    sync.Mutex
	cache map[string]tenantMaasApiEntry
}

// NewTenantMaasApiResolver wires a resolver sharing namespace, ServiceAccount token, and TLS
// configuration with DiscoverMaasApiURL. When lookupTarget is nil, in-cluster lookup applies.
func NewTenantMaasApiResolver(cfg config.EnvConfig, logger *slog.Logger, rootCAs *x509.CertPool, lookupTarget TenantLookupTargetFunc) *TenantMaasApiResolver {
	r := &TenantMaasApiResolver{
		cfg:          cfg,
		logger:       logger,
		rootCAs:      rootCAs,
		ttl:          TenantMaasApiCacheTTL,
		now:          time.Now,
		lookupTarget: lookupTarget,
		cache:        map[string]tenantMaasApiEntry{},
	}
	if r.lookupTarget == nil {
		r.lookupTarget = r.inClusterLookupTarget
	}
	return r
}

// Resolve yields the MaaS API base URL for the requested non-default tenant.
func (r *TenantMaasApiResolver) Resolve(ctx context.Context, tenant string) (string, error) {
	r.mu.Lock()
	entry, ok := r.cache[tenant]
	r.mu.Unlock()
	if ok && r.now().Before(entry.expires) {
		return entry.url, nil
	}

	internalURL, token, err := r.lookupTarget(ctx, tenant)
	if err != nil {
		return "", err
	}
	tenantsResp, err := fetchMaasApiTenants(ctx, r.cfg, r.rootCAs, internalURL, token)
	if err != nil {
		return "", err
	}
	maasApiURL, err := MaasApiURLForTenant(tenantsResp, tenant)
	if err != nil {
		return "", err
	}

	r.mu.Lock()
	r.cache[tenant] = tenantMaasApiEntry{url: maasApiURL, expires: r.now().Add(r.ttl)}
	r.mu.Unlock()
	return maasApiURL, nil
}

func (r *TenantMaasApiResolver) inClusterLookupTarget(ctx context.Context, tenant string) (string, string, error) {
	restCfg, err := clientRest.InClusterConfig()
	if err != nil {
		return "", "", fmt.Errorf("load in-cluster config for tenant maas-api lookup: %w", err)
	}
	if restCfg.BearerToken == "" {
		return "", "", fmt.Errorf("in-cluster config has no bearer token for tenant maas-api lookup")
	}

	var dynClient dynamic.Interface
	if r.cfg.MaasApiNamespace == "" {
		if dc, dynErr := dynamic.NewForConfig(restCfg); dynErr != nil {
			r.logger.Warn("Failed to create dynamic client for DSC product type; falling back to RHOAI infra namespace",
				"error", dynErr)
		} else {
			dynClient = dc
		}
	}
	namespace := ResolveMaasApiNamespace(ctx, r.cfg, r.logger, dynClient)
	return TenantMaasApiInternalURL(tenant, namespace), restCfg.BearerToken, nil
}
