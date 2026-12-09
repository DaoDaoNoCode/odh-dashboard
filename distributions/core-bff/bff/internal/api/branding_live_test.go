package api

// RHAISTRAT-3163 POC: loader reads stay outside the lock and bounded, and read failures are
// logged once per run.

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
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

// hangingStore answers every read only when the caller's context ends, like an API server that
// accepted the connection and never replies.
type hangingStore struct {
	repositories.BrandingSettingsStore
	started chan struct{}
	calls   atomic.Int32
}

func (s *hangingStore) Version(ctx context.Context) (string, error) {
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

// A read that hangs blocks only its own caller: another load's apply, the poller's stop and
// shutdown go on, and the read itself ends at readTimeout.
func TestBrandLoaderHangingReadBlocksNobodyElse(t *testing.T) {
	store := &hangingStore{started: make(chan struct{}, 1)}
	l := newBrandLoader(branding.UIDashboard, store, quietLogger())
	l.readTimeout = 200 * time.Millisecond
	l.interval = 5 * time.Millisecond

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- l.refresh(context.Background()) }()
	<-store.started

	within(t, time.Second, "applying a load while a read hangs", func() {
		l.apply(nameOnlyStored("Acme", "7"))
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

// A lasting read failure is logged once, recovery once, and a cancelled read not at all.
func TestBrandLoaderLogsReadFailuresOncePerRun(t *testing.T) {
	var logs bytes.Buffer
	store := &memoryBrandStore{err: errors.New("API down")}
	l := newBrandLoader(branding.UIDashboard, store, slog.New(slog.NewTextHandler(&logs, nil)))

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
