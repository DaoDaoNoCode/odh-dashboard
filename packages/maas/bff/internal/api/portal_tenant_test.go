package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/maas-library/bff/internal/config"
	"github.com/opendatahub-io/maas-library/bff/internal/constants"
	helper "github.com/opendatahub-io/maas-library/bff/internal/helpers"
	k8s "github.com/opendatahub-io/maas-library/bff/internal/integrations/kubernetes"
	"github.com/opendatahub-io/maas-library/bff/internal/integrations/maas"
	"github.com/opendatahub-io/maas-library/bff/internal/models"
	"github.com/opendatahub-io/maas-library/bff/internal/repositories"
)

// tenantMaasApiServer fakes a single-tenant maas-api. /v1/tenants advertises that tenant and
// names this listener as its gateway; /maas-api/v1/models answers with one model derived from the tenant id.
type tenantMaasApiServer struct {
	*httptest.Server
	modelCalls atomic.Int32
}

func newTenantMaasApiServer(t *testing.T, tenant string) *tenantMaasApiServer {
	t.Helper()
	s := &tenantMaasApiServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tenants":
			_ = json.NewEncoder(w).Encode(models.TenantsResponse{Tenants: []models.TenantInfo{{
				Name:    tenant,
				Gateway: models.GatewayMetadata{Name: tenant + "-gateway", ExternalURL: s.URL},
			}}})
		case "/maas-api/v1/models":
			s.modelCalls.Add(1)
			if got := r.Header.Get("Authorization"); got != "Bearer user-token" {
				t.Errorf("Authorization = %q, want the caller token", got)
			}
			_ = json.NewEncoder(w).Encode(models.MaaSModelsResponse{
				Object: "list",
				Data:   []models.MaaSModel{{ID: "model-of-" + tenant}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

type portalTenantTestEnv struct {
	app           *App
	defaultServer *httptest.Server
	tenantServers map[string]*tenantMaasApiServer
}

func newPortalTenantTestEnv(t *testing.T, tenants ...string) *portalTenantTestEnv {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	defaultServer := maas.CreateMaasFakeServer()
	t.Cleanup(defaultServer.Close)

	tenantServers := map[string]*tenantMaasApiServer{}
	for _, tenant := range tenants {
		tenantServers[tenant] = newTenantMaasApiServer(t, tenant)
	}

	envConfig := config.EnvConfig{MaasApiUrl: defaultServer.URL}
	repos, err := repositories.NewRepositories(logger, nil, envConfig, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewRepositories: %v", err)
	}

	resolver := helper.NewTenantMaasApiResolver(envConfig, logger, nil,
		func(_ context.Context, tenant string) (string, string, error) {
			s, ok := tenantServers[tenant]
			if !ok {
				return "", "", fmt.Errorf("no maas-api for tenant %q", tenant)
			}
			return s.URL, "sa-token", nil
		})

	return &portalTenantTestEnv{
		app: &App{
			config:        envConfig,
			logger:        logger,
			repositories:  repos,
			maasApiURL:    helper.NewMaasApiURLHolder(defaultServer.URL),
			tenantMaasApi: resolver,
		},
		defaultServer: defaultServer,
		tenantServers: tenantServers,
	}
}

func (e *portalTenantTestEnv) listModels(t *testing.T, tenantHeader string) (int, []string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/models", nil)
	if tenantHeader != "" {
		req.Header.Set(helper.PortalTenantHeader, tenantHeader)
	}
	req = req.WithContext(context.WithValue(req.Context(), constants.RequestIdentityKey,
		&k8s.RequestIdentity{Token: "user-token"}))
	rr := httptest.NewRecorder()
	handlerWithMaasApi(e.app, ListModelsHandler)(rr, req, nil)

	var body Envelope[models.MaaSModelsResponse, None]
	_ = json.NewDecoder(rr.Body).Decode(&body)
	ids := make([]string, 0, len(body.Data.Data))
	for _, m := range body.Data.Data {
		ids = append(ids, m.ID)
	}
	return rr.Code, ids
}

func TestPortalTenant_RequestsReachTheirTenantsMaasApi(t *testing.T) {
	env := newPortalTenantTestEnv(t, "tenant-a", "tenant-b")

	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		code, ids := env.listModels(t, tenant)
		if code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", tenant, code)
		}
		if len(ids) != 1 || ids[0] != "model-of-"+tenant {
			t.Fatalf("%s: models = %v, want [model-of-%s]", tenant, ids, tenant)
		}
	}
	if a, b := env.tenantServers["tenant-a"].modelCalls.Load(), env.tenantServers["tenant-b"].modelCalls.Load(); a != 1 || b != 1 {
		t.Fatalf("model calls: tenant-a=%d tenant-b=%d, want 1 each", a, b)
	}
}

func TestPortalTenant_ConcurrentRequestsDoNotMix(t *testing.T) {
	env := newPortalTenantTestEnv(t, "tenant-a", "tenant-b")

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		tenant := []string{"tenant-a", "tenant-b", ""}[i%3]
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, ids := env.listModels(t, tenant)
			if code != http.StatusOK {
				t.Errorf("tenant %q: status = %d", tenant, code)
				return
			}
			if tenant == "" {
				for _, id := range ids {
					if id == "model-of-tenant-a" || id == "model-of-tenant-b" {
						t.Errorf("default request got tenant model %q", id)
					}
				}
				return
			}
			if len(ids) != 1 || ids[0] != "model-of-"+tenant {
				t.Errorf("tenant %q: models = %v", tenant, ids)
			}
		}()
	}
	wg.Wait()
}

func TestPortalTenant_NoHeaderOrDefaultTenantUsesTodaysURL(t *testing.T) {
	env := newPortalTenantTestEnv(t, "tenant-a")

	for _, header := range []string{"", helper.DefaultTenantName} {
		code, ids := env.listModels(t, header)
		if code != http.StatusOK {
			t.Fatalf("header %q: status = %d, want 200", header, code)
		}
		if len(ids) == 0 {
			t.Fatalf("header %q: expected models from the default maas-api", header)
		}
	}
	if got := env.tenantServers["tenant-a"].modelCalls.Load(); got != 0 {
		t.Fatalf("tenant-a model calls = %d, want 0", got)
	}
}

func TestPortalTenant_InvalidHeaderIs400(t *testing.T) {
	env := newPortalTenantTestEnv(t)
	called := false
	handle := handlerWithMaasApi(env.app, func(*App, http.ResponseWriter, *http.Request, httprouter.Params) {
		called = true
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/models", nil)
	req.Header.Set(helper.PortalTenantHeader, "Not_A_Label")
	rr := httptest.NewRecorder()
	handle(rr, req, nil)

	if called {
		t.Fatal("handler should not run for an invalid tenant header")
	}
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}

func TestPortalTenant_UnknownTenantIs502(t *testing.T) {
	env := newPortalTenantTestEnv(t)
	code, _ := env.listModels(t, "tenant-missing")
	if code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", code)
	}
}

func TestPortalTenant_TenantWorksWhileDefaultDiscoveryIsPending(t *testing.T) {
	env := newPortalTenantTestEnv(t, "tenant-a")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repos, err := repositories.NewRepositories(logger, nil, config.EnvConfig{}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewRepositories: %v", err)
	}
	env.app.repositories = repos
	env.app.maasApiURL = helper.NewMaasApiURLHolder("")

	if code, _ := env.listModels(t, ""); code != http.StatusServiceUnavailable {
		t.Fatalf("default tenant status = %d, want 503", code)
	}
	if code, ids := env.listModels(t, "tenant-a"); code != http.StatusOK || len(ids) != 1 || ids[0] != "model-of-tenant-a" {
		t.Fatalf("tenant-a: status = %d, models = %v", code, ids)
	}
}

func TestGetMaaSGatewayURLHandler_Tenant(t *testing.T) {
	env := newPortalTenantTestEnv(t, "tenant-a")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway-url", nil)
	req.Header.Set(helper.PortalTenantHeader, "tenant-a")
	rr := httptest.NewRecorder()
	GetMaaSGatewayURLHandler(env.app, rr, req, nil)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	var response Envelope[models.MaaSGatewayURLResponse, None]
	if err := json.NewDecoder(rr.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if want := env.tenantServers["tenant-a"].URL + "/maas-api"; response.Data.URL != want {
		t.Fatalf("url = %q, want %q", response.Data.URL, want)
	}
}
