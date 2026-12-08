package api

// RHAISTRAT-3163 POC: inject branding into HTML responses and add HTTP handlers for brand assets.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
)

// brandAssetCSP locks down SVG delivery so scripts cannot run, including fetches that occur outside the dashboard shell.
const brandAssetCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// PageBrandingPath is where the page renderer (Node in the dashboard Pod) submits HTML to receive a branded copy.
// Browsers are not expected to call this URL directly.
const PageBrandingPath = "/page-branding"

// maxPageBrandingBytes limits request body size for pages sent through the branding pipeline.
const maxPageBrandingBytes = 4 << 20

// registerPublicBrandingRoute mounts /branding/<brand>/<file> and /page-branding. core-bff omits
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
	var brand *branding.Brand
	ui := branding.UINone
	var live branding.Live
	if l := app.brandLoaderFor(app.brandForRequest(r)); l != nil {
		v := l.current()
		brand, ui, live = v.brand, l.ui, l.liveStamp(v)
	}
	if brand == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	page, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPageBrandingBytes))
	if err != nil {
		http.Error(w, "page too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	out, err := branding.RenderIndex(page, brand, ui, live)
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
		w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/"+branding.URLPathSegment+"/")
	brandName, name, ok := strings.Cut(rest, "/")
	want := r.URL.Query().Get("v")
	var asset *branding.Asset
	if l := app.brandLoaderFor(brandName); ok && l != nil {
		asset = currentAsset(l, name)
		// A version this replica does not serve may be one another replica already serves: catch
		// up (one bounded read at a time) before answering with what is served here.
		if want != "" && (asset == nil || asset.Hash != want) {
			l.catchUp(r.Context())
			asset = currentAsset(l, name)
		}
	}
	if asset == nil {
		w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("X-Content-Type-Options", constants.XContentTypeOptionsNoSniff)
	// The ETag names the version of the bytes sent, so a page can tell whether it got the file it
	// asked for. The URL in the page carries the file's hash as ?v=, so that URL may be cached for
	// good. Any other request gets the file served now and must not cache it.
	w.Header().Set("ETag", `"`+asset.Hash+`"`)
	if want == asset.Hash {
		w.Header().Set(constants.HeaderCacheControl, constants.CacheControlImmutable)
	} else {
		w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
	}
	w.Header().Set("Content-Security-Policy", brandAssetCSP)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Length", fmt.Sprint(len(asset.Data)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(asset.Data) //nolint:gosec // G705: files that passed CheckFile on load; we send an allow-listed MIME, nosniff, and sandbox CSP on the response.
}

// currentAsset is the file name of the brand l serves now; nil when it serves no such file.
func currentAsset(l *brandLoader, name string) *branding.Asset {
	if b := l.current().brand; b != nil {
		return b.FindByName(name)
	}
	return nil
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

// GetBrandHandler serves GET /api/v1/branding/:brand: the brand this core-bff serves now and the
// state of its last load. Any signed-in user may read it.
func (app *App) GetBrandHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	name := ps.ByName("brand")
	l := app.brandLoaderFor(name)
	if !branding.Known(name) || l == nil {
		app.notFoundResponse(w, r)
		return
	}
	body, etag, err := brandAnswer(name, l)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}
	// A page that names another answer has seen a brand this replica does not serve, maybe a newer
	// one another replica loaded first. Catch up before answering, so the page is not sent back to
	// the brand it replaced.
	if inm := r.Header.Get("If-None-Match"); inm != "" && !etagMatches(inm, etag) {
		l.catchUp(r.Context())
		if body, etag, err = brandAnswer(name, l); err != nil {
			app.serverErrorResponse(w, r, err)
			return
		}
	}
	// Open pages ask about every 30 seconds; an unchanged answer costs them a 304 without a body.
	w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}

// brandAnswer is the read API answer for the brand l serves now, and its ETag.
func brandAnswer(name string, l *brandLoader) ([]byte, string, error) {
	return answerFor(name, l.ui, l.current())
}

// answerFor is the read API answer for view v of brand name, and its ETag. The page stamp
// (liveStamp) uses it too, so a page names the answer it was rendered from.
func answerFor(name string, ui branding.UI, v *brandView) ([]byte, string, error) {
	out := models.Brand{Brand: name, Version: v.version, Revision: v.revision, Status: viewStatus(v)}
	if v.brand != nil {
		// The same prefix RenderIndex stamps into the page, for the core-bff shell and the Node page alike.
		p := v.brand.PageData(branding.PublicPathFor(ui))
		out.Page = &models.BrandPage{AppName: p.AppName, AboutText: p.AboutText, LogoLight: p.LogoLight, LogoDark: p.LogoDark, Favicon: p.Favicon}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	return body, `"` + hex.EncodeToString(sum[:16]) + `"`, nil
}

// etagMatches reports whether an If-None-Match header names etag (weak comparison, as RFC 9110
// asks for If-None-Match), or is "*".
func etagMatches(ifNoneMatch, etag string) bool {
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}
