package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/opendatahub-io/maas-library/bff/internal/constants"
	helper "github.com/opendatahub-io/maas-library/bff/internal/helpers"
	"github.com/opendatahub-io/maas-library/bff/internal/integrations/maas"
)

// attachPortalTenantMaasApi picks the maas-api backend for the incoming request
// based on helper.PortalTenantHeader (PROTOTYPE; see the header constant).
//
// When the header is absent, empty, or denotes the default tenant, the handler
// yields the original request and leaves tenantURL as "". For any other tenant it
// resolves that tenant's maas-api base URL, injects it into the request context, and
// the shared MaasClient forwards the call there without altering process-wide state.
// ok is false if an error payload was already written to the response.
func (app *App) attachPortalTenantMaasApi(w http.ResponseWriter, r *http.Request) (_ *http.Request, tenantURL string, ok bool) {
	tenant, err := helper.PortalTenantFromHeader(r.Header)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return r, "", false
	}

	if tenant == "" {
		defaultURL := ""
		if app.maasApiURL != nil {
			defaultURL, _ = app.maasApiURL.URL()
		}
		app.logMaasApiTarget(r, helper.DefaultTenantName, defaultURL)
		return r, "", true
	}

	if app.tenantMaasApi == nil {
		app.serviceUnavailableResponse(w, r, "tenant maas-api lookup is not configured")
		return r, "", false
	}

	var ctx context.Context
	tenantURL, err = app.tenantMaasApi.Resolve(r.Context(), tenant)
	if err == nil {
		ctx, err = maas.WithBaseURL(r.Context(), tenantURL)
	}
	if err != nil {
		if app.logger != nil {
			app.logger.Warn("Tenant maas-api lookup failed", "tenant", tenant, "error", err)
		}
		app.errorResponse(w, r, &HTTPError{
			StatusCode: http.StatusBadGateway,
			Error: ErrorPayload{
				Code:    strconv.Itoa(http.StatusBadGateway),
				Message: fmt.Sprintf("maas-api for tenant %q is not available", tenant),
			},
		})
		return r, "", false
	}

	app.logMaasApiTarget(r, tenant, tenantURL)
	return r.WithContext(ctx), tenantURL, true
}

// logMaasApiTarget records the tenant name and maas-api host handling the request (omits tokens and user names).
func (app *App) logMaasApiTarget(r *http.Request, tenant, maasApiURL string) {
	logger, _ := r.Context().Value(constants.TraceLoggerKey).(*slog.Logger)
	if logger == nil {
		logger = app.logger
	}
	if logger == nil {
		return
	}
	host := ""
	if parsed, err := url.Parse(maasApiURL); err == nil {
		host = parsed.Host
	}
	logger.Info("maas-api target", "tenant", tenant, "maasApiHost", host, "path", r.URL.Path)
}
