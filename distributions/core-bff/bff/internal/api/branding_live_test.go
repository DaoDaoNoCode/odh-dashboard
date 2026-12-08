package api

// RHAISTRAT-3163 POC: loader reads stay outside the lock and bounded, a late load never replaces a
// newer one, read failures are logged once per run, and a core-bff without a UI keeps no loader.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

// applyNow serves stored as if a load had just finished, for tests that set the loader's state.
func (l *brandLoader) applyNow(stored *repositories.StoredBranding) {
	l.applyIfCurrent(l.current().gen, stored)
}

// hangingStore answers every read only when the caller's context ends, like an API server that
// accepted the connection and never replies.
type hangingStore struct {
	repositories.BrandingSettingsStore
	started chan struct{}
	calls   atomic.Int32
}

func (s *hangingStore) Version(ctx context.Context, _ string) (string, error) {
	s.calls.Add(1)
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return "", ctx.Err()
}

func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", what, d)
	}
}

// A read that hangs blocks only its own caller: a save's apply, the poller's stop and shutdown go
// on, and the read itself ends at readTimeout.
func TestBrandLoaderHangingReadBlocksNobodyElse(t *testing.T) {
	store := &hangingStore{started: make(chan struct{}, 1)}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, quietLogger())
	l.readTimeout = 200 * time.Millisecond
	l.interval = 5 * time.Millisecond

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- l.refresh(context.Background()) }()
	<-store.started

	within(t, time.Second, "applying a save while a read hangs", func() {
		l.applySaved(context.Background(), l.current().gen, nameOnlyStored("Acme", "7"))
	})
	assert.Equal(t, "Acme", l.current().brand.Name)

	ctx, cancel := context.WithCancel(context.Background())
	pollerDone := make(chan struct{})
	go func() {
		defer close(pollerDone)
		l.run(ctx)
	}()
	<-store.started
	within(t, time.Second, "stopping the poller while its read hangs", func() {
		cancel()
		<-pollerDone
	})

	select {
	case err := <-refreshDone:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		t.Fatal("the hanging read was not cut off at readTimeout")
	}
	assert.Equal(t, "Acme", l.current().brand.Name, "the failed read keeps the served brand")
}

// The settings GET reads with the loader when it is behind; a hanging API server makes it slow,
// not stuck, and shutdown still returns.
func TestBrandingSettingsGetWithHangingLoaderRead(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, nil))
	store := &hangingStore{BrandingSettingsStore: f.app.repositories.BrandingSettings, started: make(chan struct{}, 1)}
	f.app.brands.store = store
	f.app.brands.readTimeout = 200 * time.Millisecond

	var rr *httptest.ResponseRecorder
	within(t, 2*time.Second, "the settings GET", func() {
		rr = f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL, nil))
	})
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), `"state":"Loading"`)

	ctx, cancel := context.WithCancel(context.Background())
	f.app.brandsStop = cancel
	f.app.brandsDone.Add(1)
	go func() {
		defer f.app.brandsDone.Done()
		f.app.brands.run(ctx)
	}()
	within(t, time.Second, "stopBranding", f.app.stopBranding)
}

// A load that started before another one landed is dropped, so it cannot bring back an older
// brand; resourceVersions are never compared.
func TestBrandLoaderLateLoadDoesNotReplaceANewerOne(t *testing.T) {
	store := &memoryBrandStore{}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil, quietLogger())
	l.applyNow(nameOnlyStored("Old", "5"))

	before := l.current().gen
	l.applyNow(nameOnlyStored("Newer", "10"))
	assert.False(t, l.applyIfCurrent(before, nameOnlyStored("Older", "9")))
	assert.Equal(t, "Newer", l.current().brand.Name)

	// A save whose own apply comes late reads again instead, and serves what the read returns.
	store.set(nameOnlyStored("Newest", "11"))
	l.applySaved(context.Background(), before, nameOnlyStored("Saved", "8"))
	assert.Equal(t, "Newest", l.current().brand.Name)
	assert.Equal(t, "11", l.current().seen)

	// Without a load in between, the save is served at once and nothing is read.
	reads := store.reads.Load()
	l.applySaved(context.Background(), l.current().gen, nameOnlyStored("Saved", "12"))
	assert.Equal(t, "Saved", l.current().brand.Name)
	assert.Equal(t, reads, store.reads.Load())
}

// A lasting read failure is logged once, recovery once, and a cancelled read not at all.
func TestBrandLoaderLogsReadFailuresOncePerRun(t *testing.T) {
	var logs bytes.Buffer
	store := &memoryBrandStore{err: errors.New("API down")}
	l := newBrandLoader(branding.DefaultBrand, branding.UIDashboard, store, nil,
		slog.New(slog.NewTextHandler(&logs, nil)))

	for range 3 {
		l.poll(context.Background())
	}
	assert.Equal(t, 1, strings.Count(logs.String(), "brand read failed"))

	store.mu.Lock()
	store.err = nil
	store.mu.Unlock()
	l.poll(context.Background())
	l.poll(context.Background())
	assert.Equal(t, 1, strings.Count(logs.String(), "brand read works again"))

	store.mu.Lock()
	store.err = context.Canceled
	store.mu.Unlock()
	l.poll(context.Background())
	assert.Equal(t, 1, strings.Count(logs.String(), "brand read failed"), "a cancelled read is not a failure")
}

// With the admin API but no --branding-ui there is no loader: no service-account poll, the read
// route answers 404, and the settings status says only whether the stored brand is valid.
func TestBrandingWithoutBrandingUI(t *testing.T) {
	app := newTestApp(func(a *App) { a.config.EnableBrandingAdminAPI = true })
	require.NoError(t, app.initBranding())
	assert.Nil(t, app.brands)

	f := newBrandingFixture(t, func(a *App) { a.brands = nil })
	rr := f.do(t, httptest.NewRequest(http.MethodGet, BrandPath[:len(BrandPath)-len(":brand")]+"default", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code)

	_, body := f.get(t)
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateNone}, body.Status)

	f.seed(t, settingsCM("7", nil, nil))
	_, body = f.get(t)
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateStored}, body.Status)

	unknownKeyOnly := emptyBrandCM("8")
	unknownKeyOnly.Data = map[string]string{"productname": "Acme"}
	f.seed(t, unknownKeyOnly)
	_, body = f.get(t)
	assert.Equal(t, models.BrandingStateInvalid, body.Status.State)
	assert.NotEmpty(t, body.Status.Message)
}
