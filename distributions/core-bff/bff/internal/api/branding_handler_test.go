package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
)

const testPage = `<!doctype html><html><head><title>Red Hat OpenShift AI</title>` +
	`<link href="/rhoai-favicon.svg" rel="icon"></head><body></body></html>`

func newPageBrandingApp(t *testing.T, branded bool) *App {
	t.Helper()
	app := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if branded {
		brand, err := branding.Load("../branding/testdata/acme/dashboard")
		require.NoError(t, err)
		require.NotNil(t, brand)
		app.brand = brand
	}
	return app
}

func postPage(app *App, method, body string) *httptest.ResponseRecorder {
	return postPageFrom(app, "127.0.0.1:41000", method, body)
}

func postPageFrom(app *App, remoteAddr, method, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, PageBrandingPath, strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	app.pageBrandingHandler(rr, req)
	return rr
}

func TestPageBrandingAnswersOnlyLoopback(t *testing.T) {
	app := newPageBrandingApp(t, true)
	for _, addr := range []string{"127.0.0.1:41000", "[::1]:41000"} {
		assert.Equal(t, http.StatusOK, postPageFrom(app, addr, http.MethodPost, testPage).Code, addr)
	}
	for _, addr := range []string{"10.128.2.15:41000", "[fd00::5]:41000", "not-an-address"} {
		rr := postPageFrom(app, addr, http.MethodPost, testPage)
		assert.Equal(t, http.StatusNotFound, rr.Code, addr)
		assert.NotContains(t, rr.Body.String(), "Acme", addr)
	}
	assert.Equal(t, http.StatusNotFound, postPageFrom(app, "10.128.2.15:41000", http.MethodGet, "").Code,
		"no hint that the route exists, whatever the method")
}

func TestBrandingAssetResponseHeaders(t *testing.T) {
	app := newPageBrandingApp(t, true)
	for _, a := range app.brand.Assets() {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rr := httptest.NewRecorder()
			app.brandingAssetHandler(rr, httptest.NewRequest(method, "/branding/"+a.Hash+"/"+a.Name, nil))
			require.Equal(t, http.StatusOK, rr.Code, a.Name)
			assert.Equal(t, "image/svg+xml", rr.Header().Get("Content-Type"), a.Name)
			assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), a.Name)
			assert.Equal(t, brandAssetCSP, rr.Header().Get("Content-Security-Policy"), a.Name)
			assert.Contains(t, rr.Header().Get("Content-Security-Policy"), "sandbox")
			assert.Equal(t, "same-origin", rr.Header().Get("Cross-Origin-Resource-Policy"), a.Name)
			assert.Contains(t, rr.Header().Get("Cache-Control"), "immutable")
		}
	}
	rr := httptest.NewRecorder()
	app.brandingAssetHandler(rr, httptest.NewRequest(http.MethodGet, "/branding/0000000000000000/favicon.svg", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code, "an unknown hash is not found")
}

func TestPageBrandingWithoutBrandIsNoContent(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, false), http.MethodPost, testPage)
	assert.Equal(t, http.StatusNoContent, rr.Code)
	assert.Empty(t, rr.Body.String())
}

func TestPageBrandingAppliesBrand(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodPost, testPage)
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, "<title>Acme AI Cloud</title>")
	assert.Contains(t, body, `id="`+branding.PageElementID+`"`)
	assert.NotContains(t, body, "rhoai-favicon.svg")
	assert.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, rr.Header().Get("Content-Security-Policy"), "sandbox")
}

func TestPageBrandingRejectsOtherMethods(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodGet, "")
	assert.Equal(t, http.StatusMethodNotAllowed, rr.Code)
}

func TestPageBrandingRejectsOversizedPage(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodPost, strings.Repeat("a", maxPageBrandingBytes+1))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rr.Code)
}

func TestBrandedShellKeepsPerRequestNonce(t *testing.T) {
	t.Setenv(constants.CSPModeEnvVar, "enforce")
	staticDir := t.TempDir()
	shell := `<!doctype html><html><head><title>Red Hat OpenShift AI</title>` +
		`<script nonce="` + constants.CSPNoncePlaceholder + `" src="/app.js"></script></head><body></body></html>`
	require.NoError(t, os.WriteFile(filepath.Join(staticDir, constants.IndexHTMLFileName), []byte(shell), 0600))
	app := newTestApp(func(a *App) {
		a.config.StaticAssetsDir = staticDir
		a.config.BrandingDir = "../branding/testdata/acme/dashboard"
	})
	require.NoError(t, app.initBranding())
	require.NotNil(t, app.brandedIndex)
	ts := httptest.NewServer(app.Routes())
	defer ts.Close()

	nonceRe := regexp.MustCompile(`'nonce-([^']+)'`)
	seen := map[string]bool{}
	for _, p := range []string{"/", "/projects"} {
		resp, err := http.Get(ts.URL + p)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		m := nonceRe.FindStringSubmatch(resp.Header.Get("Content-Security-Policy"))
		require.Len(t, m, 2, "CSP header carries a nonce")
		assert.Contains(t, string(body), `nonce="`+m[1]+`"`)
		assert.NotContains(t, string(body), constants.CSPNoncePlaceholder)
		assert.Contains(t, string(body), "<title>Acme AI Cloud</title>")
		assert.Contains(t, string(body), `id="branding-json"`)
		seen[m[1]] = true
	}
	assert.Len(t, seen, 2, "every response gets a fresh nonce")
}
