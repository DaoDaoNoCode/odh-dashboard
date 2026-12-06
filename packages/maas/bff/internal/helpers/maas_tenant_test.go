package helper

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opendatahub-io/maas-library/bff/internal/config"
	"github.com/opendatahub-io/maas-library/bff/internal/models"
)

func TestPortalTenantFromHeader(t *testing.T) {
	tests := []struct {
		name    string
		value   *string
		want    string
		wantErr bool
	}{
		{name: "absent", value: nil, want: ""},
		{name: "empty", value: ptr(""), want: ""},
		{name: "whitespace", value: ptr("   "), want: ""},
		{name: "default tenant", value: ptr(DefaultTenantName), want: ""},
		{name: "other tenant", value: ptr("tenant-b"), want: "tenant-b"},
		{name: "trims whitespace", value: ptr(" tenant-b "), want: "tenant-b"},
		{name: "uppercase rejected", value: ptr("Tenant-B"), wantErr: true},
		{name: "underscore rejected", value: ptr("tenant_b"), wantErr: true},
		{name: "dot rejected", value: ptr("tenant.b"), wantErr: true},
		{name: "slash rejected", value: ptr("../tenant"), wantErr: true},
		{name: "leading hyphen rejected", value: ptr("-tenant"), wantErr: true},
		{name: "trailing hyphen rejected", value: ptr("tenant-"), wantErr: true},
		{name: "64 characters rejected", value: ptr(strings.Repeat("a", 64)), wantErr: true},
		{name: "63 characters accepted", value: ptr(strings.Repeat("a", 63)), want: strings.Repeat("a", 63)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.value != nil {
				h.Set(PortalTenantHeader, *tt.value)
			}
			got, err := PortalTenantFromHeader(h)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got tenant %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTenantMaasApiInternalURL(t *testing.T) {
	got := TenantMaasApiInternalURL("tenant-b", "redhat-ai-gateway-infra")
	want := "https://maas-api-tenant-b.redhat-ai-gateway-infra.svc.cluster.local:8443"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// newTenantsServer fakes a single tenant's maas-api /v1/tenants endpoint and bumps a request counter on each hit.
func newTenantsServer(t *testing.T, token, reportedName, externalURL string, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/tenants" {
			t.Errorf("path = %q, want /v1/tenants", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q", got)
		}
		if status != http.StatusOK {
			http.Error(w, "not found", status)
			return
		}
		_ = json.NewEncoder(w).Encode(models.TenantsResponse{
			Tenants: []models.TenantInfo{{
				Name:    reportedName,
				Gateway: models.GatewayMetadata{Name: reportedName + "-gateway", ExternalURL: externalURL},
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func newTestResolver(internalURL, token string) *TenantMaasApiResolver {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewTenantMaasApiResolver(config.EnvConfig{}, logger, nil,
		func(_ context.Context, _ string) (string, string, error) {
			return internalURL, token, nil
		})
}

func TestTenantMaasApiResolver_Resolve(t *testing.T) {
	const token = "sa-token"

	t.Run("returns the tenant's external MaaS API URL", func(t *testing.T) {
		server, _ := newTenantsServer(t, token, "tenant-b", "https://tenant-b.example.com", http.StatusOK)
		got, err := newTestResolver(server.URL, token).Resolve(context.Background(), "tenant-b")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := "https://tenant-b.example.com/maas-api"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("rejects a response for another tenant and does not cache it", func(t *testing.T) {
		server, calls := newTenantsServer(t, token, "tenant-c", "https://tenant-c.example.com", http.StatusOK)
		resolver := newTestResolver(server.URL, token)
		for i := 0; i < 2; i++ {
			_, err := resolver.Resolve(context.Background(), "tenant-b")
			if err == nil || !strings.Contains(err.Error(), `did not return tenant "tenant-b"`) {
				t.Fatalf("attempt %d: error = %v, want tenant mismatch", i, err)
			}
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("maas-api calls = %d, want 2 (failures are not cached)", got)
		}
	})

	t.Run("not found status", func(t *testing.T) {
		server, _ := newTenantsServer(t, token, "tenant-b", "", http.StatusNotFound)
		_, err := newTestResolver(server.URL, token).Resolve(context.Background(), "tenant-b")
		if err == nil || !strings.Contains(err.Error(), "404") {
			t.Fatalf("error = %v, want 404", err)
		}
	})

	t.Run("unreachable maas-api", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		unreachable := server.URL
		server.Close()
		_, err := newTestResolver(unreachable, token).Resolve(context.Background(), "tenant-b")
		if err == nil {
			t.Fatal("expected error for unreachable maas-api")
		}
	})

	t.Run("empty externalUrl", func(t *testing.T) {
		server, _ := newTenantsServer(t, token, "tenant-b", "", http.StatusOK)
		_, err := newTestResolver(server.URL, token).Resolve(context.Background(), "tenant-b")
		if err == nil {
			t.Fatal("expected error for empty externalUrl")
		}
	})

	t.Run("cache hit until the TTL expires", func(t *testing.T) {
		server, calls := newTenantsServer(t, token, "tenant-b", "https://tenant-b.example.com", http.StatusOK)
		resolver := newTestResolver(server.URL, token)
		now := time.Unix(1_000_000, 0)
		resolver.now = func() time.Time { return now }

		for i := 0; i < 3; i++ {
			if _, err := resolver.Resolve(context.Background(), "tenant-b"); err != nil {
				t.Fatalf("resolve %d: %v", i, err)
			}
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("maas-api calls = %d, want 1 (cache hit)", got)
		}

		now = now.Add(TenantMaasApiCacheTTL + time.Second)
		if _, err := resolver.Resolve(context.Background(), "tenant-b"); err != nil {
			t.Fatalf("resolve after TTL: %v", err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("maas-api calls = %d, want 2 after TTL", got)
		}
	})
}

func TestMaasApiURLForTenant(t *testing.T) {
	got, err := MaasApiURLForTenant(models.TenantsResponse{Tenants: []models.TenantInfo{{
		Name:    "tenant-b",
		Gateway: models.GatewayMetadata{Name: "tenant-b-gateway", ExternalURL: "https://tenant-b.example.com/"},
	}}}, "tenant-b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "https://tenant-b.example.com/maas-api"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	if _, err := MaasApiURLForTenant(models.TenantsResponse{}, "tenant-b"); err == nil {
		t.Fatal("expected error for empty tenants")
	}
}

func ptr(s string) *string { return &s }
