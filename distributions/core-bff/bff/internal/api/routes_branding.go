package api

import (
	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
)

// RHAISTRAT-3163 POC: administrative endpoints under Settings > Branding.
const (
	BrandingSettingsPath     = APIPathPrefix + APIVersion + "/branding"
	BrandingSettingsFilePath = BrandingSettingsPath + "/files/:slot"
)

// registerBrandingAdminRoutes hooks up the branding settings API when
// --enable-branding-admin-api is on and the deployment targets OpenShift. Other configurations expose no
// matching routes (404): xKS would force callers to supply their own ConfigMap rights, and
// MaaS portal core-bff—serving organisation users—does not turn the flag on.
func (app *App) registerBrandingAdminRoutes(r *httprouter.Router) {
	if !app.config.EnableBrandingAdminAPI || app.config.PlatformType != config.PlatformOpenShift {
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
