package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	k8s "github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/integrations/kubernetes"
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
	stored := sampleStored(t, "7")
	stored.Revision = 3
	store.set(stored)
	app.brands.applyNow(stored)

	first := get("")
	require.Equal(t, http.StatusOK, first.Code)
	etag := first.Header().Get("ETag")
	require.Regexp(t, `^"[0-9a-f]{32}"$`, etag)
	assert.Equal(t, "application/json", first.Header().Get("Content-Type"))
	assert.Contains(t, first.Body.String(), `"revision":3`)
	assert.Equal(t, etag, get("").Header().Get("ETag"), "the same answer has the same ETag")

	for _, header := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		rr := get(header)
		assert.Equal(t, http.StatusNotModified, rr.Code, header)
		assert.Empty(t, rr.Body.Bytes(), header)
		assert.Equal(t, etag, rr.Header().Get("ETag"), header)
		assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store", header)
	}
	assert.Equal(t, http.StatusOK, get(`"other"`).Code)

	beta := nameOnlyStored("Beta", "8")
	store.set(beta)
	app.brands.applyNow(beta)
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
// brand read per catchUpGap, so they cannot turn into a stream of reads.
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
	app.brands.endCatchUpGap()
	missing := getAsset(app, http.MethodGet, "/branding/default/favicon.png?v=1234")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	assert.Contains(t, missing.Header().Get("Cache-Control"), "no-store", "a 404 is not cached")
	assert.Equal(t, versionReads+1, store.version.Load())

	wrongMethod := getAsset(app, http.MethodPost, "/branding/default/favicon.svg")
	assert.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code)
	assert.Contains(t, wrongMethod.Header().Get("Cache-Control"), "no-store", "a 405 is not cached")
}

// endCatchUpGap lets the next catch-up read start at once.
func (l *brandLoader) endCatchUpGap() {
	l.catchUpMu.Lock()
	defer l.catchUpMu.Unlock()
	l.catchUpEnd = time.Time{}
}

// The read an asset request makes is bounded: a hanging API server delays the answer by at most
// catchUpTimeout, and the file served now still goes out.
func TestBrandAssetReadIsBounded(t *testing.T) {
	stored := sampleStored(t, "7")
	store := &hangingStore{started: make(chan struct{}, 1)}
	app := newBrandReplica(store, stored)
	favicon := app.brands.current().brand.Favicon

	var rr *httptest.ResponseRecorder
	within(t, catchUpTimeout+time.Second, "an asset request during a hanging read", func() {
		rr = getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=0000000000000000")
	})
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, string(favicon.Data), rr.Body.String())
	assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store")
}

// The catch-up read must stay clearly below the dashboard Node proxy's 2 s headersTimeout for
// brand files, or a slow read turns into a 504 there.
func TestCatchUpTimeoutStaysBelowTheNodeProxyTimeout(t *testing.T) {
	assert.LessOrEqual(t, catchUpTimeout, 1500*time.Millisecond)
}

// Many requests for a version this replica does not serve, while the API server is slow: exactly
// one read runs, every request waits for it at most catchUpTimeout, and a request inside the gap
// after it does not start another.
func TestCatchUpRunsOneReadForConcurrentRequests(t *testing.T) {
	stored := sampleStored(t, "7")
	store := &hangingStore{started: make(chan struct{}, 1)}
	app := newBrandReplica(store, stored)

	const n = 6
	var wg sync.WaitGroup
	var slowest atomic.Int64
	start := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=0000000000000000")
			assert.Equal(t, http.StatusOK, rr.Code)
			took := int64(time.Since(start))
			for {
				cur := slowest.Load()
				if took <= cur || slowest.CompareAndSwap(cur, took) {
					break
				}
			}
		}()
	}
	within(t, catchUpTimeout+time.Second, "concurrent asset requests during a hanging read", wg.Wait)
	assert.Equal(t, int32(1), store.calls.Load(), "one read for all of them")
	assert.Less(t, time.Duration(slowest.Load()), catchUpTimeout+300*time.Millisecond,
		"nobody waits for a read of its own")

	getAsset(app, http.MethodGet, "/branding/default/favicon.svg?v=0000000000000001")
	assert.Equal(t, int32(1), store.calls.Load(), "the gap counts from the end of the read")
}

// A request that goes away while it waits for the catch-up read leaves at once; the read goes on
// for the others.
func TestCatchUpWaiterLeavesWhenItsRequestEnds(t *testing.T) {
	store := &hangingStore{started: make(chan struct{}, 1)}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, quietLogger())

	first := make(chan struct{})
	go func() {
		defer close(first)
		l.catchUp(context.Background())
	}()
	<-store.started

	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan struct{})
	go func() {
		defer close(left)
		l.catchUp(ctx)
	}()
	cancel()
	within(t, 200*time.Millisecond, "a cancelled waiter", func() { <-left })
	within(t, catchUpTimeout+time.Second, "the catch-up read", func() { <-first })
	assert.Equal(t, int32(1), store.calls.Load())
}

// A catch-up read that runs into its own short deadline is not logged as a failed read, so the next
// poll does not log that reads work again.
func TestCatchUpDeadlineIsNotAFailure(t *testing.T) {
	var logs bytes.Buffer
	store := &hangingStore{started: make(chan struct{}, 1)}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil,
		slog.New(slog.NewTextHandler(&logs, nil)))
	within(t, catchUpTimeout+time.Second, "the catch-up read", func() { l.catchUp(context.Background()) })
	assert.NotContains(t, logs.String(), "brand read failed")
	assert.False(t, l.readFailing.Load())
}

// Flip-back across replicas: a page took the new brand from one pod, and its next check lands on a
// pod that has not polled since the save. That pod catches up before it answers, so the page gets a
// 304 for the brand it has, not the old brand back.
func TestBrandAPICatchesUpForAnAnswerItDoesNotServe(t *testing.T) {
	store := &memoryBrandStore{}
	old := sampleStored(t, "7")
	store.set(old)
	replica := func() *App {
		app := newTestApp(func(a *App) {
			a.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, a.logger)
		})
		app.brands.applyNow(old)
		return app
	}
	a, b := replica(), replica()
	get := func(app *App, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, APIPathPrefix+APIVersion+"/branding/default", nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rr := httptest.NewRecorder()
		app.Routes().ServeHTTP(rr, req)
		return rr
	}
	oldTag := get(b, "").Header().Get("ETag")

	saved := nameOnlyStored("Beta", "8")
	saved.Revision = 2
	store.set(saved)
	a.brands.applyNow(saved)
	fromA := get(a, oldTag)
	require.Equal(t, http.StatusOK, fromA.Code)
	newTag := fromA.Header().Get("ETag")
	require.NotEqual(t, oldTag, newTag)

	reads := store.version.Load()
	fromB := get(b, newTag)
	assert.Equal(t, http.StatusNotModified, fromB.Code, "b caught up and has the page's brand")
	assert.Equal(t, newTag, fromB.Header().Get("ETag"))
	assert.Equal(t, reads+1, store.version.Load(), "one read")

	reads = store.version.Load()
	assert.Equal(t, http.StatusNotModified, get(b, newTag).Code)
	assert.Equal(t, reads, store.version.Load(), "a matching answer needs no read")
}

// countingUserClient answers SelfSubjectReviews and counts them.
type countingUserClient struct {
	stubDynClient
	calls atomic.Int32
	err   error
}

func (c *countingUserClient) GetUser(context.Context, *k8s.RequestIdentity) (string, error) {
	c.calls.Add(1)
	if c.err != nil {
		return "", c.err
	}
	return "reader", nil
}

// The read API reviews a token once per identityCacheTTL, not on every check; a failed review is
// not cached; every request still gets its audit line.
func TestBrandAPIReviewsATokenOnce(t *testing.T) {
	var logs bytes.Buffer
	client := &countingUserClient{}
	app := newTestApp(func(a *App) {
		a.logger = slog.New(slog.NewTextHandler(&logs, nil))
		a.kubernetesClientFactory = &staticClientFactory{client: client}
		a.brands = newBrandLoader(branding.DefaultBrand, branding.UIDashboard, &memoryBrandStore{}, nil, a.logger)
	})
	app.brands.applyNow(sampleStored(t, "7"))
	routes := app.Routes()
	get := func() int {
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, APIPathPrefix+APIVersion+"/branding/default", nil))
		return rr.Code
	}
	for range 3 {
		assert.Equal(t, http.StatusOK, get())
	}
	assert.Equal(t, int32(1), client.calls.Load(), "one review for three checks")
	assert.Equal(t, 3, strings.Count(logs.String(), "user=reader"), "an audit line per request")

	failing := &countingUserClient{err: assert.AnError}
	app.kubernetesClientFactory = &staticClientFactory{client: failing}
	routes = app.Routes()
	for range 2 {
		assert.Equal(t, http.StatusInternalServerError, get())
	}
	assert.Equal(t, int32(2), failing.calls.Load(), "a failed review is not cached")
}

func TestIdentityCache(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newIdentityCache(time.Minute, 2)
	c.now = func() time.Time { return now }
	id := func(token string) *k8s.RequestIdentity { return &k8s.RequestIdentity{Token: k8s.NewBearerToken(token)} }

	_, ok := c.get(id("a"))
	assert.False(t, ok)
	c.put(id("a"), "alice")
	user, ok := c.get(id("a"))
	assert.True(t, ok)
	assert.Equal(t, "alice", user)
	_, ok = c.get(&k8s.RequestIdentity{Token: k8s.NewBearerToken("a"), DevFallback: true})
	assert.False(t, ok, "a fallback identity is another key")

	now = now.Add(time.Minute)
	_, ok = c.get(id("a"))
	assert.False(t, ok, "expired after the TTL")

	c.put(id("a"), "alice")
	now = now.Add(time.Second)
	c.put(id("b"), "bob")
	c.put(id("c"), "carol")
	assert.Equal(t, 2, c.size(), "bounded")
	_, ok = c.get(id("a"))
	assert.False(t, ok, "the entry that expires soonest went first")
	_, ok = c.get(id("c"))
	assert.True(t, ok)

	c.put(id("d"), "")
	_, ok = c.get(id("d"))
	assert.False(t, ok, "no empty names")

	var none *identityCache
	none.put(id("a"), "alice")
	_, ok = none.get(id("a"))
	assert.False(t, ok)
}
