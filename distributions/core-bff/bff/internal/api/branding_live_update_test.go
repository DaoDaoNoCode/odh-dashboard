package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

// Open pages ask the read API about every 30 seconds; an unchanged answer is a 304 without a body.
func TestGetBrandAPIETag(t *testing.T) {
	store := &memoryBrandStore{}
	app := newTestApp(func(a *App) {
		a.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, a.logger)
	})
	get := func(ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, APIPathPrefix+APIVersion+"/branding/default", nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rr := httptest.NewRecorder()
		app.Routes().ServeHTTP(rr, req)
		return rr
	}
	app.brands.applyNow(sampleStored(t, "7"))

	first := get("")
	require.Equal(t, http.StatusOK, first.Code)
	etag := first.Header().Get("ETag")
	require.Regexp(t, `^"[0-9a-f]{32}"$`, etag)
	assert.Equal(t, "application/json", first.Header().Get("Content-Type"))
	assert.Equal(t, etag, get("").Header().Get("ETag"), "the same answer has the same ETag")

	for _, header := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		rr := get(header)
		assert.Equal(t, http.StatusNotModified, rr.Code, header)
		assert.Empty(t, rr.Body.Bytes(), header)
		assert.Equal(t, etag, rr.Header().Get("ETag"), header)
		assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store", header)
	}
	assert.Equal(t, http.StatusOK, get(`"other"`).Code)

	app.brands.applyNow(nameOnlyStored("Beta", "8"))
	changed := get(etag)
	require.Equal(t, http.StatusOK, changed.Code, "a new brand is sent in full")
	assert.NotEqual(t, etag, changed.Header().Get("ETag"))
	assert.Contains(t, changed.Body.String(), `"appName":"Beta"`)
}

// newBrandReplica is one core-bff that serves brand files from store, as a pod behind the route.
func newBrandReplica(store repositories.BrandingSettingsStore, stored *repositories.StoredBranding) *App {
	app := &App{logger: quietLogger()}
	app.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, app.logger)
	app.brands.applyNow(stored)
	return app
}

// withFavicon returns a copy of stored at resourceVersion rv whose favicon differs.
func withFavicon(t *testing.T, stored *repositories.StoredBranding, rv string) *repositories.StoredBranding {
	t.Helper()
	next := *stored
	next.ResourceVersion = rv
	next.BinaryData = map[string][]byte{}
	for k, v := range stored.BinaryData {
		next.BinaryData[k] = v
	}
	changed := bytes.Replace(stored.BinaryData["favicon.svg"], []byte("#0b7a75"), []byte("#7a0b30"), 1)
	require.NotEqual(t, stored.BinaryData["favicon.svg"], changed)
	next.BinaryData["favicon.svg"] = changed
	return &next
}

// Replica skew: a page learns a new brand from one pod, then its request for the new file lands on
// a pod that has not polled since the save. That pod reads the brand once and serves the new
// bytes under the new URL, never the old bytes, so the open page cannot keep the old picture.
func TestBrandAssetForAVersionAnotherReplicaServes(t *testing.T) {
	store := &memoryBrandStore{}
	old := sampleStored(t, "7")
	store.set(old)
	a, b := newBrandReplica(store, old), newBrandReplica(store, old)
	oldHash := b.brands.current().brand.Favicon.Hash

	saved := withFavicon(t, old, "8")
	store.set(saved)
	a.brands.applyNow(saved) // the pod that took the save, or polled first
	newFavicon := a.brands.current().brand.Favicon
	require.NotEqual(t, oldHash, newFavicon.Hash)
	require.Equal(t, oldHash, b.brands.current().brand.Favicon.Hash, "b has not polled yet")

	versionReads := store.version.Load()
	rr := getAsset(b, http.MethodGet, "/branding/default/favicon.svg?v="+newFavicon.Hash)
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, string(newFavicon.Data), rr.Body.String(), "the new bytes, not the old ones under the new URL")
	assert.Equal(t, `"`+newFavicon.Hash+`"`, rr.Header().Get("ETag"))
	assert.Contains(t, rr.Header().Get("Cache-Control"), "immutable")
	assert.Equal(t, versionReads+1, store.version.Load(), "one read of the brand")
	assert.Equal(t, "8", b.brands.current().version, "the read also moved b to the new brand")

	// The file b already serves needs no read.
	versionReads = store.version.Load()
	rr = getAsset(b, http.MethodGet, "/branding/default/logo-light.svg?v="+b.brands.current().brand.LogoLight.Hash)
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, versionReads, store.version.Load())
}

// A version no replica serves (an old page, or a made-up value) gets the file served now, not
// cached, with an ETag that tells the page which version it got. Such requests start at most one
// brand read per assetRefreshGap, so they cannot turn into a stream of reads.
func TestBrandAssetUnknownVersionIsRateLimited(t *testing.T) {
	store := &memoryBrandStore{}
	stored := sampleStored(t, "7")
	store.set(stored)
	app := newBrandReplica(store, stored)
	favicon := app.brands.current().brand.Favicon

	versionReads := store.version.Load()
	for i := 0; i < 5; i++ {
		rr := getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=000000000000000"+string(rune('0'+i)))
		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, string(favicon.Data), rr.Body.String())
		assert.Equal(t, `"`+favicon.Hash+`"`, rr.Header().Get("ETag"), "names the version sent")
		assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store")
	}
	assert.Equal(t, versionReads+1, store.version.Load(), "one read for five requests within the gap")

	// A file the served brand lacks also gets one read, then 404.
	versionReads = store.version.Load()
	app.brands.lastAssetRefresh = time.Time{}
	assert.Equal(t, http.StatusNotFound, getAsset(app, http.MethodGet, "/branding/default/favicon.png?v=1234").Code)
	assert.Equal(t, versionReads+1, store.version.Load())
}

// The read an asset request makes is bounded: a hanging API server delays the answer by at most
// assetRefreshTimeout, and the file served now still goes out.
func TestBrandAssetReadIsBounded(t *testing.T) {
	stored := sampleStored(t, "7")
	store := &hangingStore{started: make(chan struct{}, 1)}
	app := newBrandReplica(store, stored)
	favicon := app.brands.current().brand.Favicon

	var rr *httptest.ResponseRecorder
	within(t, assetRefreshTimeout+time.Second, "an asset request during a hanging read", func() {
		rr = getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=0000000000000000")
	})
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, string(favicon.Data), rr.Body.String())
	assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store")
}
