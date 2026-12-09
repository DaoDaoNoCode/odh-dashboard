package api

import (
	"github.com/julienschmidt/httprouter"
)

// RHAISTRAT-3163 POC: branding endpoints. No path names a brand: core-bff picks the brand for each
// request (brandForRequest).
const (
	BrandPath = APIPathPrefix + APIVersion + "/branding/config"
)

// registerBrandingRoutes registers the read API when this core-bff loads a brand. Without a
// loader there is no matching route (404).
func (app *App) registerBrandingRoutes(r *httprouter.Router) {
	if app.brands == nil {
		return
	}
	r.GET(BrandPath, app.secureRoute(app.GetBrandHandler))
}
