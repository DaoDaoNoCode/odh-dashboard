package api

// RHAISTRAT-3163 POC: core-bff picks up brand data at runtime. The loader watches the brand ConfigMap
// via the service account (metadata on each pass, a full fetch only after resourceVersion moves),
// checks the payload, then updates both the in-memory brand and the rendered index.html atomically.
// Pod restart is unnecessary when branding changes.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"sync"
	"sync/atomic"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

const (
	// brandPollInterval controls how frequently each core-bff instance probes the brand ConfigMap resourceVersion.
	brandPollInterval = 5 * time.Second
	// brandReadTimeout caps a single probe so a wedged API server cannot block the loader indefinitely.
	brandReadTimeout = 10 * time.Second
)

// brandView captures one frozen snapshot from the loader. Consumers load it once via atomic.Pointer, which
// guarantees the brand and the HTML derived from it are always a matched pair.
type brandView struct {
	// loaded stays false until the inaugural ConfigMap read completes successfully.
	loaded bool
	// seen holds the last observed resourceVersion; empty when no ConfigMap is present.
	seen string
	// empty indicates the ConfigMap at seen carries no brand payload (or was missing).
	empty bool
	// refused explains why seen was rejected; blank when acceptance succeeded.
	refused string
	// version is the resourceVersion backing the active brand; empty selects the built-in default appearance.
	version string
	// brand is what this UI exposes; nil falls back to the default appearance.
	brand *branding.Brand
	// index is index.html after branding.RenderIndex; nil means ship the on-disk build artifact unchanged.
	index []byte
}

// brandLoader maintains a single UI's branding as the cluster ConfigMap evolves.
type brandLoader struct {
	key    string
	ui     branding.UI
	store  repositories.BrandingSettingsStore
	logger *slog.Logger
	// page holds index.html from the static bundle, read once at startup; nil when that directory lacks the file.
	page     []byte
	interval time.Duration

	// mu orders refresh and swap so stale reads cannot overwrite fresher state.
	mu   sync.Mutex
	view atomic.Pointer[brandView]
}

func newBrandLoader(key string, ui branding.UI, store repositories.BrandingSettingsStore, page []byte, logger *slog.Logger) *brandLoader {
	l := &brandLoader{key: key, ui: ui, store: store, page: page, logger: logger, interval: brandPollInterval}
	l.view.Store(&brandView{empty: true})
	return l
}

// current yields the snapshot request handlers should trust. The pointer is never nil.
func (l *brandLoader) current() *brandView { return l.view.Load() }

// refresh fetches resourceVersion and, when it differs, reloads the ConfigMap. Failures leave the
// previously published brand untouched.
func (l *brandLoader) refresh(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	version, err := l.store.Version(ctx, l.key)
	if err != nil {
		return err
	}
	if cur := l.current(); cur.loaded && cur.seen == version {
		return nil
	}
	var stored *repositories.StoredBranding
	if version != "" {
		if stored, err = l.store.Get(ctx, l.key); err != nil {
			return err
		}
	}
	l.applyLocked(stored)
	return nil
}

// apply ingests a ConfigMap the caller just persisted (save or reset) so the replica that wrote it
// reflects the change immediately without waiting for the poll loop.
func (l *brandLoader) apply(stored *repositories.StoredBranding) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.applyLocked(stored)
}

func (l *brandLoader) applyLocked(stored *repositories.StoredBranding) {
	cur := l.current()
	if stored == nil {
		if !cur.loaded || cur.seen != "" || cur.brand != nil {
			l.logger.Info("no brand stored; serving the default page", slog.String("brand", l.key))
		}
		l.view.Store(&brandView{loaded: true, empty: true})
		return
	}
	rv := stored.ResourceVersion
	if cur.loaded && cur.seen == rv {
		return
	}
	parsed, err := branding.ParseStored(stored.Data, stored.BinaryData)
	if err != nil {
		l.refuse(cur, rv, err.Error())
		return
	}
	brand := parsed.For(l.ui, l.key)
	var index []byte
	if brand != nil && l.page != nil {
		if index, err = branding.RenderIndex(l.page, brand); err != nil {
			l.logger.Error("brand page rendering failed", slog.String("brand", l.key), slog.Any("error", err))
			l.refuse(cur, rv, "the page could not be rendered with this brand")
			return
		}
	}
	l.view.Store(&brandView{loaded: true, seen: rv, empty: parsed == nil, version: rv, brand: brand, index: index})
	if brand == nil {
		l.logger.Info("brand loaded; nothing to serve for this UI", slog.String("brand", l.key), slog.String("version", rv))
		return
	}
	l.logger.Info("brand loaded", slog.String("brand", l.key), slog.String("version", rv),
		slog.String("ui", string(l.ui)), slog.Int("assets", len(brand.Assets())))
}

// refuse marks rv as unusable while continuing to expose whatever brand was active beforehand.
func (l *brandLoader) refuse(cur *brandView, rv, reason string) {
	next := *cur
	next.loaded, next.seen, next.empty, next.refused = true, rv, false, reason
	l.view.Store(&next)
	l.logger.Warn("stored brand refused; keeping the brand served before",
		slog.String("brand", l.key), slog.String("version", rv), slog.String("reason", reason),
		slog.String("servedVersion", cur.version))
}

// run loops on the poll interval until ctx is cancelled.
func (l *brandLoader) run(ctx context.Context) {
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.poll(ctx)
		}
	}
}

func (l *brandLoader) poll(ctx context.Context) {
	readCtx, cancel := context.WithTimeout(ctx, brandReadTimeout)
	defer cancel()
	if err := l.refresh(readCtx); err != nil && !errors.Is(err, context.Canceled) {
		l.logger.Warn("brand read failed; keeping the current brand", slog.String("brand", l.key), slog.Any("error", err))
	}
}

// status reports whether this core-bff instance is aligned with the cluster ConfigMap at storedVersion ("" if missing).
func (l *brandLoader) status(storedVersion string, storedEmpty bool) models.BrandingStatus {
	cur := l.current()
	if cur.loaded && cur.seen == storedVersion {
		return viewStatus(cur)
	}
	if storedEmpty && cur.brand == nil {
		return models.BrandingStatus{State: models.BrandingStateNone}
	}
	return models.BrandingStatus{State: models.BrandingStateLoading}
}

// viewStatus maps the loader's latest snapshot into an API-facing branding state.
func viewStatus(v *brandView) models.BrandingStatus {
	switch {
	case !v.loaded:
		return models.BrandingStatus{State: models.BrandingStateLoading}
	case v.refused != "":
		return models.BrandingStatus{State: models.BrandingStateInvalid, Message: v.refused}
	case v.empty:
		return models.BrandingStatus{State: models.BrandingStateNone}
	default:
		return models.BrandingStatus{State: models.BrandingStateLive}
	}
}

// brandForRequest centralizes how an HTTP request maps to a brand key. Presently all traffic uses
// the default brand; future org-scoped routing should confine its logic here.
func (app *App) brandForRequest(_ *http.Request) string {
	return branding.DefaultBrand
}

// brandLoaderFor looks up the loader for brand; nil when this core-bff instance does not manage that key.
func (app *App) brandLoaderFor(brand string) *brandLoader {
	if app.brands == nil || brand != app.brands.key {
		return nil
	}
	return app.brands
}

// initBranding wires the loader when core-bff hosts a branded UI (--branding-ui) or exposes the admin
// settings API, then starts the background poller. The initial refresh runs before NewApp returns so
// cluster branding is live from request one. A botched first read is logged only; polls keep trying while the default page is shown.
func (app *App) initBranding() error {
	ui, err := branding.ParseUI(app.config.BrandingUI)
	if err != nil {
		return fmt.Errorf("invalid --branding-ui: %w", err)
	}
	if ui == branding.UINone && !app.config.EnableBrandingAdminAPI {
		app.logger.Info("branding off: no --branding-ui")
		return nil
	}
	if app.repositories == nil || app.repositories.BrandingSettings == nil {
		app.logger.Warn("branding off: no brand store")
		return nil
	}
	var page []byte
	if ui != branding.UINone && app.config.StaticAssetsDir != "" {
		page, err = os.ReadFile(path.Join(app.config.StaticAssetsDir, constants.IndexHTMLFileName))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read index.html for branding: %w", err)
		}
	}
	app.brands = newBrandLoader(branding.DefaultBrand, ui, app.repositories.BrandingSettings, page, app.logger)

	ctx, cancel := context.WithCancel(context.Background())
	app.brandsStop = cancel
	app.brands.poll(ctx)
	app.brandsDone.Add(1)
	go func() {
		defer app.brandsDone.Done()
		app.brands.run(ctx)
	}()
	return nil
}

// stopBranding cancels polling and blocks until the goroutine exits.
func (app *App) stopBranding() {
	if app.brandsStop != nil {
		app.brandsStop()
		app.brandsDone.Wait()
	}
}
