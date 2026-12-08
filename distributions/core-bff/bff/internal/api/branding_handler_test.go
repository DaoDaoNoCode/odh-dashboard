package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

const testPage = `<!doctype html><html><head><title>Red Hat OpenShift AI</title>` +
	`<link href="/rhoai-favicon.svg" rel="icon"></head><body></body></html>`

// memoryBrandStore implements BrandingSettingsStore using a single ConfigMap held in memory.
type memoryBrandStore struct {
	mu      sync.Mutex
	stored  *repositories.StoredBranding
	err     error
	reads   atomic.Int32
	version atomic.Int32
}

func (s *memoryBrandStore) set(stored *repositories.StoredBranding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored = stored
}

func (s *memoryBrandStore) Version(context.Context, string) (string, error) {
	s.version.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", s.err
	}
	if s.stored == nil {
		return "", nil
	}
	return s.stored.ResourceVersion, nil
}

func (s *memoryBrandStore) Get(context.Context, string) (*repositories.StoredBranding, error) {
	s.reads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stored, s.err
}

func (s *memoryBrandStore) Save(context.Context, string, repositories.BrandingContent, string, string) (*repositories.StoredBranding, error) {
	return nil, errors.New("not used")
}

func (s *memoryBrandStore) Reset(context.Context, string, string, string) (*repositories.StoredBranding, error) {
	return nil, errors.New("not used")
}

// sampleStored builds a StoredBranding at resource version rv from the Acme fixtures under internal/branding/testdata/acme.
func sampleStored(t *testing.T, rv string) *repositories.StoredBranding {
	t.Helper()
	files, err := filepath.Glob("../branding/testdata/acme/*.svg")
	require.NoError(t, err)
	require.Len(t, files, 6)
	binary := map[string][]byte{}
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		binary[filepath.Base(f)] = body
	}
	return &repositories.StoredBranding{
		Data:            map[string]string{branding.KeyProductName: "Acme AI Cloud", branding.KeyPortalName: "Acme Model Portal"},
		BinaryData:      binary,
		ResourceVersion: rv,
	}
}

func nameOnlyStored(name, rv string) *repositories.StoredBranding {
	return &repositories.StoredBranding{Data: map[string]string{branding.KeyProductName: name}, ResourceVersion: rv}
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newPageBrandingApp(t *testing.T, branded bool) *App {
	t.Helper()
	store := &memoryBrandStore{}
	app := &App{logger: quietLogger()}
	app.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, app.logger)
	if branded {
		stored := sampleStored(t, "7")
		store.set(stored)
		app.brands.applyNow(stored)
		require.NotNil(t, app.brands.current().brand)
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

func getAsset(app *App, method, url string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	app.brandingAssetHandler(rr, httptest.NewRequest(method, url, nil))
	return rr
}

func TestBrandingAssetResponseHeaders(t *testing.T) {
	app := newPageBrandingApp(t, true)
	for _, a := range app.brands.current().brand.Assets() {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rr := getAsset(app, method, "/branding/default/"+a.Name+"?v="+a.Hash)
			require.Equal(t, http.StatusOK, rr.Code, a.Name)
			assert.Equal(t, "image/svg+xml", rr.Header().Get("Content-Type"), a.Name)
			assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), a.Name)
			assert.Equal(t, brandAssetCSP, rr.Header().Get("Content-Security-Policy"), a.Name)
			assert.Contains(t, rr.Header().Get("Content-Security-Policy"), "sandbox")
			assert.Equal(t, "same-origin", rr.Header().Get("Cross-Origin-Resource-Policy"), a.Name)
			assert.Contains(t, rr.Header().Get("Cache-Control"), "immutable", "the hashed URL may be cached for good")
		}
	}
}

func TestBrandingAssetByBrandAndName(t *testing.T) {
	app := newPageBrandingApp(t, true)
	favicon := app.brands.current().brand.Favicon

	rr := getAsset(app, http.MethodGet, "/branding/default/favicon.svg")
	require.Equal(t, http.StatusOK, rr.Code, "served by name, so a replica that has not seen the hash still answers")
	assert.Equal(t, string(favicon.Data), rr.Body.String())
	assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store", "without the current hash the file must not be cached")

	rr = getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=0000000000000000")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store", "an old hash gets today's file, not cached")

	for _, url := range []string{
		"/branding/acme/favicon.svg",
		"/branding/default/portal-favicon.svg",
		"/branding/default/favicon.png",
		"/branding/default",
		"/branding/" + favicon.Hash + "/favicon.svg",
	} {
		assert.Equal(t, http.StatusNotFound, getAsset(app, http.MethodGet, url).Code, url)
	}
	assert.Equal(t, http.StatusNotFound, getAsset(newPageBrandingApp(t, false), http.MethodGet, "/branding/default/favicon.svg").Code)
	assert.Equal(t, http.StatusNotFound, getAsset(&App{logger: quietLogger()}, http.MethodGet, "/branding/default/favicon.svg").Code,
		"branding off")
}

func TestPageBrandingWithoutBrandIsNoContent(t *testing.T) {
	for name, app := range map[string]*App{
		"nothing stored": newPageBrandingApp(t, false),
		"branding off":   {logger: quietLogger()},
	} {
		rr := postPage(app, http.MethodPost, testPage)
		assert.Equal(t, http.StatusNoContent, rr.Code, name)
		assert.Empty(t, rr.Body.String(), name)
	}
}

func TestPageBrandingAppliesBrand(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodPost, testPage)
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, "<title>Acme AI Cloud</title>")
	assert.Contains(t, body, `id="`+branding.PageElementID+`"`)
	assert.Contains(t, body, `href="/branding/default/favicon.svg?v=`)
	assert.NotContains(t, body, ` href="/rhoai-favicon.svg"`)
	assert.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, rr.Header().Get("Content-Security-Policy"), "sandbox")
}

// The Node handler POSTs the shell on each hit with no caching; updated branding therefore appears on the following request.
func TestPageBrandingFollowsTheLoader(t *testing.T) {
	app := newPageBrandingApp(t, true)
	app.brands.applyNow(nameOnlyStored("Acme Next", "8"))
	body := postPage(app, http.MethodPost, testPage).Body.String()
	assert.Contains(t, body, "<title>Acme Next</title>")
	assert.Contains(t, body, "rhoai-favicon.svg", "the new brand has no favicon")
}

func TestPageBrandingRejectsOtherMethods(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodGet, "")
	assert.Equal(t, http.StatusMethodNotAllowed, rr.Code)
}

func TestPageBrandingRejectsOversizedPage(t *testing.T) {
	rr := postPage(newPageBrandingApp(t, true), http.MethodPost, strings.Repeat("a", maxPageBrandingBytes+1))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rr.Code)
}

func TestBrandForRequestIsTheDefaultBrand(t *testing.T) {
	app := &App{}
	assert.Equal(t, branding.DefaultBrand, app.brandForRequest(httptest.NewRequest(http.MethodGet, "/", nil)))
}

func TestBrandLoaderLifecycle(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIPortal, store, []byte(testPage), quietLogger())
	assert.Equal(t, models.BrandingStateLoading, viewStatus(l.current()).State, "nothing read yet")

	require.NoError(t, l.refresh(context.Background()))
	assert.Equal(t, models.BrandingStateNone, viewStatus(l.current()).State, "no ConfigMap")
	assert.Zero(t, store.reads.Load(), "no full read without a ConfigMap")

	store.set(sampleStored(t, "7"))
	require.NoError(t, l.refresh(context.Background()))
	v := l.current()
	assert.Equal(t, models.BrandingStateLive, viewStatus(v).State)
	assert.Equal(t, "Acme Model Portal", v.brand.Name, "the portal's fields")
	assert.Contains(t, string(v.index), "<title>Acme Model Portal</title>", "the page is rendered with the brand it is stored with")
	assert.Equal(t, int32(1), store.reads.Load())

	for range 3 {
		require.NoError(t, l.refresh(context.Background()))
	}
	assert.Equal(t, int32(1), store.reads.Load(), "an unchanged resourceVersion costs a metadata read only")
	assert.Same(t, v, l.current(), "and swaps nothing")

	store.set(&repositories.StoredBranding{ResourceVersion: "8"})
	require.NoError(t, l.refresh(context.Background()))
	assert.Nil(t, l.current().brand, "an emptied ConfigMap serves the default page")
	assert.Nil(t, l.current().index)
	assert.Equal(t, models.BrandingStateNone, viewStatus(l.current()).State)
}

func TestBrandLoaderKeepsTheLastGoodBrand(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, []byte(testPage), quietLogger())

	store.set(nameOnlyStored("<bad>", "3"))
	require.NoError(t, l.refresh(context.Background()))
	v := l.current()
	assert.Nil(t, v.brand, "no good brand since start: the default page")
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateInvalid, Message: "productName: must not contain <, > or control characters"}, viewStatus(v))

	store.set(nameOnlyStored("Acme", "4"))
	require.NoError(t, l.refresh(context.Background()))
	good := l.current()
	require.NotNil(t, good.brand)

	store.set(nameOnlyStored("", "5"))
	require.NoError(t, l.refresh(context.Background()))
	v = l.current()
	assert.Same(t, good.brand, v.brand, "a refused brand keeps the one served before")
	assert.Equal(t, pageStamp(t, string(good.index)).AppName, pageStamp(t, string(v.index)).AppName)
	_, etag, err := brandAnswer(branding.DefaultBrand, l)
	require.NoError(t, err)
	assert.Equal(t, etag, pageStamp(t, string(v.index)).ETag, "the page names the answer with the refusal")
	assert.Equal(t, "4", v.version)
	assert.Equal(t, models.BrandingStateInvalid, viewStatus(v).State)
	reads := store.reads.Load()
	require.NoError(t, l.refresh(context.Background()))
	assert.Equal(t, reads, store.reads.Load(), "a refused version is not read again")

	store.err = errors.New("API down")
	assert.Error(t, l.refresh(context.Background()))
	assert.Same(t, v, l.current(), "a read error changes nothing")
}

func TestBrandLoaderStatusAgainstTheStoredVersion(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, quietLogger())
	l.applyNow(nameOnlyStored("Acme", "7"))
	assert.Equal(t, models.BrandingStateLive, l.status("7", false).State)
	assert.Equal(t, models.BrandingStateLoading, l.status("8", false).State, "a newer version not read yet")
	assert.Equal(t, models.BrandingStateLoading, l.status("8", true).State, "still serving a brand while the stored one is empty")
	l.applyNow(&repositories.StoredBranding{ResourceVersion: "9"})
	assert.Equal(t, models.BrandingStateNone, l.status("10", true).State, "nothing served, nothing stored")
}

// Consumers load brand plus rendered page atomically, avoiding mismatches when apply/refresh
// replaces state concurrently; execute this test under -race.
func TestBrandLoaderConcurrentReadsDuringSwaps(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, []byte(testPage), quietLogger())
	app := &App{logger: quietLogger(), brands: l}
	l.applyNow(nameOnlyStored("Brand 0", "100"))

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				v := app.brandLoaderFor(branding.DefaultBrand).current()
				if v.brand == nil {
					continue
				}
				if !strings.Contains(string(v.index), "<title>"+v.brand.Name+"</title>") {
					t.Errorf("page of another brand served with %q", v.brand.Name)
					return
				}
				rr := postPage(app, http.MethodPost, testPage)
				if rr.Code != http.StatusOK {
					t.Errorf("page-branding answered %d", rr.Code)
					return
				}
			}
		}()
	}
	for i := 1; i <= 200; i++ {
		rv := strconv.Itoa(100 + i)
		if i%2 == 0 {
			l.applyNow(nameOnlyStored("Brand "+strconv.Itoa(i), rv))
		} else {
			store.set(nameOnlyStored("Brand "+strconv.Itoa(i), rv))
			require.NoError(t, l.refresh(context.Background()))
		}
	}
	cancel()
	wg.Wait()
	assert.Equal(t, "Brand 200", l.current().brand.Name)
}

func TestBrandLoaderPollsUntilStopped(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, quietLogger())
	l.interval = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		l.run(ctx)
		close(done)
	}()
	store.set(nameOnlyStored("Acme", "7"))
	require.Eventually(t, func() bool {
		b := l.current().brand
		return b != nil && b.Name == "Acme"
	}, 2*time.Second, 5*time.Millisecond, "another replica's save shows within a poll")
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the poller did not stop")
	}
	calls := store.version.Load()
	time.Sleep(30 * time.Millisecond)
	assert.Equal(t, calls, store.version.Load(), "no reads after stop")
}

func TestInitBrandingOff(t *testing.T) {
	app := newTestApp()
	require.NoError(t, app.initBranding())
	assert.Nil(t, app.brands)
	app.stopBranding()

	app = newTestApp(func(a *App) { a.config.BrandingUI = "sideways" })
	assert.Error(t, app.initBranding())
}

func TestGetBrandAPI(t *testing.T) {
	store := &memoryBrandStore{}
	app := newTestApp(func(a *App) {
		a.brands = newBrandLoader(branding.DefaultBrand, branding.UIPortal, store, []byte(`<html><head>`+
			`<link rel="icon" href="/maas-portal/favicon.svg"></head></html>`), a.logger)
	})
	get := func() (int, models.Brand) {
		rr := httptest.NewRecorder()
		app.Routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, APIPathPrefix+APIVersion+"/branding/default", nil))
		var out models.Brand
		if rr.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
			assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store")
		}
		return rr.Code, out
	}
	code, out := get()
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, models.Brand{Brand: "default", Status: models.BrandingStatus{State: models.BrandingStateLoading}}, out)

	app.brands.applyNow(sampleStored(t, "7"))
	_, out = get()
	assert.Equal(t, "7", out.Version)
	assert.Equal(t, models.BrandingStateLive, out.Status.State)
	require.NotNil(t, out.Page)
	b := app.brands.current().brand
	assert.Equal(t, models.BrandPage{
		AppName:   "Acme Model Portal",
		LogoLight: "/maas-portal/branding/default/logo-light.svg?v=" + b.LogoLight.Hash,
		LogoDark:  "/maas-portal/branding/default/logo-dark.svg?v=" + b.LogoDark.Hash,
		Favicon:   "/maas-portal/branding/default/favicon.svg?v=" + b.Favicon.Hash,
	}, *out.Page)
}

// The brand URLs in the read API are the ones stamped into the page users get, and they reach the
// file, for both UIs. Each core-bff holds a shell whose own asset prefix differs from where users
// reach brand files: the dashboard pod's core-bff index.html puts its favicon under /images/ (users
// get the Node backend's page instead), and the portal's sits under /maas-portal/ (the HTTPRoute
// strips that prefix before the request reaches core-bff).
func TestBrandURLsInReadAPIMatchThePageAndResolve(t *testing.T) {
	brandingJSON := regexp.MustCompile(`<script id="branding-json" type="application/json">(.*?)</script>`)
	for _, tc := range []struct {
		ui         branding.UI
		shell      string
		stripRoute string // what the route in front of the pod removes from the path
		nodePage   string // page the Node backend hands over; empty when Node does not serve this UI
	}{
		{branding.UIDashboard,
			`<html><head><title>Open Data Hub</title><link href="/images/favicon.ico" rel="icon" type="image/x-icon"></head><body></body></html>`,
			"", `<html><head><title>Red Hat OpenShift AI</title><link href="/rhoai-favicon.svg" rel="icon"></head><body></body></html>`},
		{branding.UIPortal,
			`<html><head><title>MaaS Portal</title><link href="/maas-portal/red-hat-ai-favicon.svg" rel="icon"></head><body></body></html>`,
			"/maas-portal", ""},
	} {
		t.Run(string(tc.ui), func(t *testing.T) {
			staticDir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(staticDir, constants.IndexHTMLFileName), []byte(tc.shell), 0600))
			app := newTestApp(func(a *App) {
				a.config.StaticAssetsDir = staticDir
				a.brands = newBrandLoader(branding.DefaultBrand, tc.ui, &memoryBrandStore{}, []byte(tc.shell), a.logger)
			})
			stored := sampleStored(t, "7")
			stored.Revision = 4
			app.brands.applyNow(stored)

			rr := httptest.NewRecorder()
			app.Routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, APIPathPrefix+APIVersion+"/branding/default", nil))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			apiETag := rr.Header().Get("ETag")
			require.NotEmpty(t, apiETag)
			var api models.Brand
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &api))
			require.NotNil(t, api.Page)

			pages := map[string]string{}
			rr = httptest.NewRecorder()
			app.Routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
			pages["core-bff shell"] = rr.Body.String()
			if tc.nodePage != "" {
				pages["Node page"] = postPage(app, http.MethodPost, tc.nodePage).Body.String()
			}
			for name, page := range pages {
				m := brandingJSON.FindStringSubmatch(page)
				require.Len(t, m, 2, name)
				var stamped models.BrandPage
				require.NoError(t, json.Unmarshal([]byte(m[1]), &stamped), name)
				assert.Equal(t, stamped.LogoLight, api.Page.LogoLight, name)
				assert.Equal(t, stamped.LogoDark, api.Page.LogoDark, name)
				assert.Equal(t, stamped.Favicon, api.Page.Favicon, name)
				assert.Contains(t, page, `href="`+api.Page.Favicon+`"`, name)
				// The page names the answer it was rendered from, so its first check can send
				// If-None-Match and its revision guard starts from the stored save count.
				live := pageStamp(t, page)
				assert.Equal(t, apiETag, live.ETag, name)
				assert.Equal(t, int64(4), live.Revision, name)
			}

			for _, u := range []string{api.Page.LogoLight, api.Page.LogoDark, api.Page.Favicon} {
				require.True(t, strings.HasPrefix(u, branding.PublicPathFor(tc.ui)+"branding/default/"), u)
				res := getAsset(app, http.MethodGet, strings.TrimPrefix(u, tc.stripRoute))
				assert.Equal(t, http.StatusOK, res.Code, u)
				assert.NotContains(t, res.Header().Get("Content-Type"), "text/html", u)
			}
		})
	}
}

// pageStamp is the branding JSON a rendered page carries.
func pageStamp(t *testing.T, page string) branding.PageBranding {
	t.Helper()
	m := regexp.MustCompile(`<script id="branding-json" type="application/json">(.*?)</script>`).FindStringSubmatch(page)
	require.Len(t, m, 2, "the page carries branding JSON")
	var out branding.PageBranding
	require.NoError(t, json.Unmarshal([]byte(m[1]), &out))
	return out
}

// After a save, the Node page is stamped with the answer the read API gives for the new brand.
func TestPageBrandingStampsTheReadAPIAnswer(t *testing.T) {
	app := newPageBrandingApp(t, true)
	next := nameOnlyStored("Acme Next", "8")
	next.Revision = 6
	app.brands.applyNow(next)
	_, etag, err := brandAnswer(branding.DefaultBrand, app.brands)
	require.NoError(t, err)
	live := pageStamp(t, postPage(app, http.MethodPost, testPage).Body.String())
	assert.Equal(t, etag, live.ETag)
	assert.Equal(t, int64(6), live.Revision)
}

func TestBrandedShellKeepsPerRequestNonce(t *testing.T) {
	t.Setenv(constants.CSPModeEnvVar, "enforce")
	staticDir := t.TempDir()
	shell := `<!doctype html><html><head><title>Red Hat OpenShift AI</title>` +
		`<script nonce="` + constants.CSPNoncePlaceholder + `" src="/app.js"></script></head><body></body></html>`
	require.NoError(t, os.WriteFile(filepath.Join(staticDir, constants.IndexHTMLFileName), []byte(shell), 0600))
	app := newTestApp(func(a *App) {
		a.config.StaticAssetsDir = staticDir
		a.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, &memoryBrandStore{}, []byte(shell), a.logger)
	})
	app.brands.applyNow(sampleStored(t, "7"))
	require.NotNil(t, app.brands.current().index)
	ts := httptest.NewServer(app.Routes())
	defer ts.Close()

	fetch := func(p string) (string, string) {
		resp, err := http.Get(ts.URL + p)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return string(body), resp.Header.Get("Content-Security-Policy")
	}
	nonceRe := regexp.MustCompile(`'nonce-([^']+)'`)
	seen := map[string]bool{}
	for _, p := range []string{"/", "/projects"} {
		body, csp := fetch(p)
		m := nonceRe.FindStringSubmatch(csp)
		require.Len(t, m, 2, "CSP header carries a nonce")
		assert.Contains(t, body, `nonce="`+m[1]+`"`)
		assert.NotContains(t, body, constants.CSPNoncePlaceholder)
		assert.Contains(t, body, "<title>Acme AI Cloud</title>")
		assert.Contains(t, body, `id="branding-json"`)
		seen[m[1]] = true
	}
	assert.Len(t, seen, 2, "every response gets a fresh nonce")

	app.brands.applyNow(nameOnlyStored("Acme Next", "8"))
	body, _ := fetch("/")
	assert.Contains(t, body, "<title>Acme Next</title>", "a new brand shows without a restart")
	app.brands.applyNow(&repositories.StoredBranding{ResourceVersion: "9"})
	body, _ = fetch("/")
	assert.Contains(t, body, "<title>Red Hat OpenShift AI</title>", "an emptied brand serves the built page")
}
