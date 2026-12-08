package api

import (
	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
)

// RHAISTRAT-3163 POC: branding endpoints. Every path names the brand; only "default" exists.
const (
	BrandPath                = APIPathPrefix + APIVersion + "/branding/:brand"
	BrandingSettingsPath     = BrandPath + "/settings"
	BrandingSettingsFilePath = BrandingSettingsPath + "/files/:slot"
)

// registerBrandingRoutes registers the read API when this core-bff loads a brand, and the admin
// settings API when --enable-branding-admin-api is on and the platform is OpenShift. Other
// configurations expose no matching routes (404): on xKS callers would need their own ConfigMap
// rights, and the MaaS portal's core-bff, which serves organization users, does not set the flag.
func (app *App) registerBrandingRoutes(r *httprouter.Router) {
	if app.brands != nil {
		// Open pages ask this route about twice a minute while visible; the identity cache saves a
		// SelfSubjectReview on most of those asks. See identity_cache.go.
		r.GET(BrandPath, app.secureCachedRoute(newIdentityCache(identityCacheTTL, identityCacheSize), app.GetBrandHandler))
	}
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
