package api

// RHAISTRAT-3163 POC: inject branding into HTML responses and add HTTP handlers for brand assets.

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
)

// brandAssetCSP locks down SVG delivery so scripts cannot run, including fetches that occur outside the dashboard shell.
const brandAssetCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// PageBrandingPath is where the page renderer (Node in the dashboard Pod) submits HTML to receive a branded copy.
// Browsers are not expected to call this URL directly.
const PageBrandingPath = "/page-branding"

// maxPageBrandingBytes limits request body size for pages sent through the branding pipeline.
const maxPageBrandingBytes = 4 << 20

// initBranding reads branding configuration from disk at boot and rewrites index.html when the file exists.
// Missing branding or index.html under static assets does not stop startup; remaining handlers still register.
func (app *App) initBranding() error {
	brand, err := branding.Load(app.config.BrandingDir)
	if err != nil {
		// Bad branding data should not take down the UI — record the failure and serve the stock page.
		app.logger.Error("branding not applied", slog.String("dir", app.config.BrandingDir), slog.Any("error", err))
		return nil
	}
	if brand == nil {
		app.logger.Info("no branding configured; serving the default page")
		return nil
	}
	app.brand = brand

	page, err := os.ReadFile(path.Join(app.config.StaticAssetsDir, constants.IndexHTMLFileName))
	if errors.Is(err, os.ErrNotExist) {
		app.logger.Info("branding loaded; no index.html to render in the static directory")
		return nil
	}
	if err != nil {
		return fmt.Errorf("read index.html for branding: %w", err)
	}
	rendered, err := branding.RenderIndex(page, brand)
	if err != nil {
		return fmt.Errorf("render branded index.html: %w", err)
	}
	app.brandedIndex = rendered
	app.logger.Info("branding applied",
		slog.String("name", brand.Name),
		slog.Int("assets", len(brand.Assets())))
	return nil
}

func (app *App) serveBrandedIndex(w http.ResponseWriter) {
	w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(app.brandedIndex)
}

// registerPublicBrandingRoute mounts /branding/<hash>/<file> and /page-branding. core-bff omits
// auth on these paths; access for unsigned browsers is enforced by whatever sits in front of
// core-bff.
func (app *App) registerPublicBrandingRoute(mux *http.ServeMux) {
	mux.Handle("/"+branding.URLPathSegment+"/", app.publicRouteFunc(app.brandingAssetHandler))
	mux.Handle(PageBrandingPath, app.publicRouteFunc(app.pageBrandingHandler))
}

// pageBrandingHandler applies branding to HTML from an upstream renderer. With branding disabled it
// answers 204 so the caller keeps its original body. text/plain plus a sandbox CSP keeps casual
// browser access from treating the payload as executable HTML.
func (app *App) pageBrandingHandler(w http.ResponseWriter, r *http.Request) {
	// Only the pod-local Node backend on loopback may use this handler; everyone else receives 404.
	if !fromLoopback(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if app.brand == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	page, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPageBrandingBytes))
	if err != nil {
		http.Error(w, "page too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	out, err := branding.RenderIndex(page, app.brand)
	if err != nil {
		app.logger.Error("page branding failed", slog.Any("error", err))
		http.Error(w, "page branding failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", constants.XContentTypeOptionsNoSniff)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
	_, _ = w.Write(out)
}

func (app *App) brandingAssetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/"+branding.URLPathSegment+"/")
	hash, name, ok := strings.Cut(rest, "/")
	var asset *branding.Asset
	if ok && app.brand != nil {
		asset = app.brand.Find(hash, name)
	}
	if asset == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("X-Content-Type-Options", constants.XContentTypeOptionsNoSniff)
	w.Header().Set(constants.HeaderCacheControl, constants.CacheControlImmutable)
	w.Header().Set("Content-Security-Policy", brandAssetCSP)
	w.Header().Set("Content-Length", fmt.Sprint(len(asset.Data)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(asset.Data) //nolint:gosec // G705: files from the operator; we send an allow-listed MIME, nosniff, and sandbox CSP on the response.
}

// fromLoopback reports whether the TCP client is this Pod (or localhost in local development).
func fromLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
