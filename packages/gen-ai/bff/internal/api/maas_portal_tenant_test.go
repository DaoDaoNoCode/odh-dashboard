package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/gen-ai/internal/config"
	"github.com/opendatahub-io/gen-ai/internal/constants"
	"github.com/opendatahub-io/gen-ai/internal/integrations"
	"github.com/opendatahub-io/gen-ai/internal/integrations/bffclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAttachBFFMaaSClient_PortalTenantHeader checks that AttachBFFMaaSClient wires a MaaS BFF client to
// forward x-odh-portal-tenant from the incoming request when set, and to omit that header when it is missing.
func TestAttachBFFMaaSClient_PortalTenantHeader(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	tests := []struct {
		name       string
		tenant     string
		wantTenant string
	}{
		{name: "forwards the tenant header", tenant: "tenant-b", wantTenant: "tenant-b"},
		{name: "no header, nothing forwarded", tenant: "", wantTenant: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotTenant []string
			maasBFF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotTenant = r.Header.Values(constants.PortalTenantHeader)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"object":"list","data":[]}}`))
			}))
			defer maasBFF.Close()

			bffConfig := bffclient.NewDefaultBFFClientConfig()
			bffConfig.ServiceConfigs[bffclient.BFFTargetMaaS].DevOverrideURL = maasBFF.URL
			app := &App{
				config:           config.EnvConfig{AuthMethod: config.AuthMethodUser},
				logger:           logger,
				bffClientFactory: bffclient.NewRealClientFactory(bffConfig, nil, false, logger),
			}

			handler := app.AttachBFFMaaSClient(func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
				client := bffclient.GetClient(r.Context(), bffclient.BFFTargetMaaS)
				require.NotNil(t, client)
				var out map[string]any
				require.NoError(t, client.Call(r.Context(), http.MethodGet, "/models", nil, &out))
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/gen-ai/api/v1/maas/models", nil)
			if tt.tenant != "" {
				req.Header.Set(constants.PortalTenantHeader, tt.tenant)
			}
			req = req.WithContext(context.WithValue(req.Context(), constants.RequestIdentityKey,
				&integrations.RequestIdentity{Token: "user-token"}))
			rr := httptest.NewRecorder()
			handler(rr, req, nil)

			require.Equal(t, http.StatusOK, rr.Code)
			if tt.wantTenant == "" {
				assert.Empty(t, gotTenant)
			} else {
				assert.Equal(t, []string{tt.wantTenant}, gotTenant)
			}
		})
	}
}

// TestModelsAA_MaaSSource_ForwardsPortalTenantHeader mirrors the portal "Model endpoints" route:
// GET /api/v1/aaa/models?sources=maas should trigger an inter-BFF GET /models against maas-ui with x-odh-portal-tenant present.
func TestModelsAA_MaaSSource_ForwardsPortalTenantHeader(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	var gotPath string
	var gotTenant []string
	maasBFF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotTenant = r.Header.Values(constants.PortalTenantHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"object":"list","data":[{"id":"model-of-tenant-b","object":"model","url":"https://tenant-b.example.com/llm/model-of-tenant-b"}]}}`))
	}))
	defer maasBFF.Close()

	bffConfig := bffclient.NewDefaultBFFClientConfig()
	bffConfig.ServiceConfigs[bffclient.BFFTargetMaaS].DevOverrideURL = maasBFF.URL
	app := &App{
		config:           config.EnvConfig{AuthMethod: config.AuthMethodUser},
		logger:           logger,
		bffClientFactory: bffclient.NewRealClientFactory(bffConfig, nil, false, logger),
	}
	handler := app.AttachOptionalNamespace(app.AttachBFFMaaSClient(app.ModelsAAHandler))

	req := httptest.NewRequest(http.MethodGet, "/gen-ai/api/v1/aaa/models?sources=maas", nil)
	req.Header.Set(constants.PortalTenantHeader, "tenant-b")
	req = req.WithContext(context.WithValue(req.Context(), constants.RequestIdentityKey,
		&integrations.RequestIdentity{Token: "user-token"}))
	rr := httptest.NewRecorder()
	handler(rr, req, nil)

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Equal(t, "/models", gotPath)
	assert.Equal(t, []string{"tenant-b"}, gotTenant)
	assert.Contains(t, rr.Body.String(), "model-of-tenant-b")
}
