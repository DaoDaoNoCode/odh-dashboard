package api

import (
	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
)

// RHAISTRAT-3163 POC: branding endpoints. No path names a brand: core-bff picks the brand for each
// request (brandForRequest).
const (
	BrandPath                = APIPathPrefix + APIVersion + "/branding/config"
	BrandingSettingsPath     = APIPathPrefix + APIVersion + "/branding/settings"
	BrandingSettingsFilePath = BrandingSettingsPath + "/files/:slot"
)

// registerBrandingRoutes registers the read API when this core-bff loads a brand, and the admin
// settings API when it serves the dashboard's brand (--branding-ui=dashboard) on OpenShift. Other
// configurations expose no matching routes (404): on xKS callers would need their own ConfigMap
// rights, and the MaaS portal's core-bff (--branding-ui=portal) serves organization users.
func (app *App) registerBrandingRoutes(r *httprouter.Router) {
	if app.brands == nil {
		return
	}
	r.GET(BrandPath, app.secureRoute(app.GetBrandHandler))
	if app.brands.ui != branding.UIDashboard || app.config.PlatformType != config.PlatformOpenShift {
		return
	}
	admin := func(h httprouter.Handle) httprouter.Handle {
		return app.requirePlatform(config.PlatformOpenShift, app.secureAdminRoute(h))
	}
	r.GET(BrandingSettingsPath, admin(app.GetBrandingSettingsHandler))
	r.PUT(BrandingSettingsPath, admin(app.SaveBrandingSettingsHandler))
	r.DELETE(BrandingSettingsPath, admin(app.ResetBrandingSettingsHandler))
	r.GET(BrandingSettingsFilePath, admin(app.GetBrandingSettingsFileHandler))
}
