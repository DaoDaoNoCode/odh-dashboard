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
	// brandReadTimeout caps one read (a poll, or the read a settings request makes) so a hanging API
	// server cannot hold up the poller, a page request or shutdown.
	brandReadTimeout = 10 * time.Second
	// catchUpTimeout caps the catch-up read (see catchUp), and so how long a request waits for it.
	// On the dashboard, brand file requests go through the Node backend's proxy, whose
	// headersTimeout for them is 2 s (BRANDING_ASSET_TIMEOUT_MS in backend/src/utils/pageBranding.ts).
	// This must stay clearly below that timeout, or a slow catch-up read becomes a 504 there.
	catchUpTimeout = time.Second
	// catchUpGap is the least time from the end of one catch-up read to the start of the next, so
	// requests that name unknown versions cannot turn into a stream of reads against the API server.
	catchUpGap = time.Second
)

// brandView captures one frozen snapshot from the loader. Consumers load it once via atomic.Pointer, which
// guarantees the brand and the HTML derived from it are always a matched pair.
type brandView struct {
	// gen counts the snapshots stored so far. A load that started at one gen is applied only while
	// gen is unchanged; see applyIfCurrent.
	gen uint64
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
	// revision is the save counter of the stored brand at version (repositories.StoredBranding.Revision).
	revision int64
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
	page        []byte
	interval    time.Duration
	readTimeout time.Duration

	// mu serialises the swap only. Reads from the API server happen outside it, so a hanging read
	// blocks just its own caller.
	mu   sync.Mutex
	view atomic.Pointer[brandView]
	// readFailing is true from the first failed read until a read works again, so a lasting failure
	// is logged once instead of on every poll.
	readFailing atomic.Bool

	// base is the context catch-up reads run in: the loader's lifetime, not a request's.
	base context.Context
	// catchUpMu guards catchUpDone and catchUpEnd. catchUpDone is closed when the catch-up read in
	// flight ends and is nil while none runs; catchUpEnd is when the last one ended.
	catchUpMu   sync.Mutex
	catchUpDone chan struct{}
	catchUpEnd  time.Time
}

func newBrandLoader(key string, ui branding.UI, store repositories.BrandingSettingsStore, page []byte, logger *slog.Logger) *brandLoader {
	l := &brandLoader{key: key, ui: ui, store: store, page: page, logger: logger,
		interval: brandPollInterval, readTimeout: brandReadTimeout, base: context.Background()}
	l.view.Store(&brandView{empty: true})
	return l
}

// current yields the snapshot request handlers should trust. The pointer is never nil.
func (l *brandLoader) current() *brandView { return l.view.Load() }

// refresh reads the resourceVersion and, when it differs from the one last seen, the whole
// ConfigMap, bounded by readTimeout. Failures leave the served brand untouched. The reads run
// without the lock; the result is applied only if no other load landed meanwhile.
func (l *brandLoader) refresh(ctx context.Context) error {
	return l.read(ctx, false)
}

// read is refresh. catchUp marks the bounded catch-up read, whose own deadline is not a failure.
func (l *brandLoader) read(ctx context.Context, catchUp bool) error {
	ctx, cancel := context.WithTimeout(ctx, l.readTimeout)
	defer cancel()
	start := l.current()
	version, err := l.store.Version(ctx, l.key)
	if err != nil {
		l.readFailed(ctx, err, catchUp)
		return err
	}
	if start.loaded && start.seen == version {
		l.readWorked()
		return nil
	}
	var stored *repositories.StoredBranding
	if version != "" {
		if stored, err = l.store.Get(ctx, l.key); err != nil {
			l.readFailed(ctx, err, catchUp)
			return err
		}
	}
	l.readWorked()
	l.applyIfCurrent(start.gen, stored)
	return nil
}

// catchUp reads the brand once for a request that names a brand this core-bff does not serve: a
// brand file ?v= it has no file for, or a read API If-None-Match that is not its answer. Replicas
// poll on their own, so an open page can learn a new brand from one replica and then ask another
// that has not polled yet; reading now lets that replica answer with the new brand instead of
// sending the page back to the old one.
//
// One catch-up read runs at a time. A request that comes while it runs does not start another: it
// waits until that read ends or its own request ends, whichever is first. The read belongs to no
// request (it runs in the loader's context, which shutdown cancels), so a caller that leaves does
// not cut it short for the others; catchUpTimeout bounds it, so no request waits longer than that. A new read starts no sooner than catchUpGap after the last
// one ended; a request inside the gap answers with what is served now.
func (l *brandLoader) catchUp(ctx context.Context) {
	l.catchUpMu.Lock()
	done := l.catchUpDone
	if done == nil {
		if !l.catchUpEnd.IsZero() && time.Since(l.catchUpEnd) < catchUpGap {
			l.catchUpMu.Unlock()
			return
		}
		done = make(chan struct{})
		l.catchUpDone = done
		go l.catchUpRead(l.base, done)
	}
	l.catchUpMu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// catchUpRead runs the catch-up read, then records its end and releases the requests waiting for it.
func (l *brandLoader) catchUpRead(base context.Context, done chan struct{}) {
	defer func() {
		l.catchUpMu.Lock()
		l.catchUpDone = nil
		l.catchUpEnd = time.Now()
		l.catchUpMu.Unlock()
		close(done)
	}()
	ctx, cancel := context.WithTimeout(base, catchUpTimeout)
	defer cancel()
	_ = l.read(ctx, true)
}

// applySaved serves what a save or reset just wrote, so the replica that wrote it shows the change
// at once. gen is the snapshot generation taken before the write. If another load landed during
// the write, which of the two is newer is unknown (resourceVersions are not ordered), so it reads
// again instead: a read that starts after the write sees that write or a later one.
func (l *brandLoader) applySaved(ctx context.Context, gen uint64, stored *repositories.StoredBranding) {
	if l.applyIfCurrent(gen, stored) {
		return
	}
	_ = l.refresh(ctx)
}

// applyIfCurrent applies stored only if no snapshot was stored since generation gen, so a read or
// write that finished earlier cannot replace a load that landed after it started.
func (l *brandLoader) applyIfCurrent(gen uint64, stored *repositories.StoredBranding) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.current().gen != gen {
		return false
	}
	l.applyLocked(stored)
	return true
}

// readFailed logs the first failure of a run of failed reads. A cancelled context (a page that
// went away, or shutdown) is not a failure, and neither is a catch-up read that ran into its own
// short deadline: the next poll, with the full readTimeout, decides.
func (l *brandLoader) readFailed(ctx context.Context, err error, catchUp bool) {
	if errors.Is(err, context.Canceled) || (catchUp && ctx.Err() != nil) {
		return
	}
	if !l.readFailing.Swap(true) {
		l.logger.Warn("brand read failed; keeping the current brand (logged again only after a read works)",
			slog.String("brand", l.key), slog.Any("error", err))
	}
}

func (l *brandLoader) readWorked() {
	if l.readFailing.Swap(false) {
		l.logger.Info("brand read works again", slog.String("brand", l.key))
	}
}

func (l *brandLoader) applyLocked(stored *repositories.StoredBranding) {
	cur := l.current()
	if stored == nil {
		if !cur.loaded || cur.seen != "" || cur.brand != nil {
			l.logger.Info("no brand stored; serving the default page", slog.String("brand", l.key))
		}
		l.view.Store(&brandView{gen: cur.gen + 1, loaded: true, empty: true})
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
	next := &brandView{gen: cur.gen + 1, loaded: true, seen: rv, empty: parsed == nil, version: rv,
		revision: stored.Revision, brand: brand}
	if next.index, err = l.renderIndex(next); err != nil {
		l.logger.Error("brand page rendering failed", slog.String("brand", l.key), slog.Any("error", err))
		l.refuse(cur, rv, "the page could not be rendered with this brand")
		return
	}
	l.view.Store(next)
	if brand == nil {
		l.logger.Info("brand loaded; nothing to serve for this UI", slog.String("brand", l.key), slog.String("version", rv))
		return
	}
	l.logger.Info("brand loaded", slog.String("brand", l.key), slog.String("version", rv),
		slog.String("ui", string(l.ui)), slog.Int("assets", len(brand.Assets())))
}

// renderIndex is index.html with v's brand, stamped with the read API answer for v; nil when v
// has no brand or there is no index.html to render.
func (l *brandLoader) renderIndex(v *brandView) ([]byte, error) {
	if v.brand == nil || l.page == nil {
		return nil, nil
	}
	return branding.RenderIndex(l.page, v.brand, l.ui, l.liveStamp(v))
}

// liveStamp names the read API answer for v, for the page rendered from v. An answer that cannot
// be built stamps nothing; the page then starts its checks as an unstamped page does.
func (l *brandLoader) liveStamp(v *brandView) branding.Live {
	_, etag, err := answerFor(l.key, l.ui, v)
	if err != nil {
		return branding.Live{}
	}
	return branding.Live{ETag: etag, Revision: v.revision}
}

// refuse marks rv as unusable while continuing to expose whatever brand was active beforehand.
func (l *brandLoader) refuse(cur *brandView, rv, reason string) {
	next := *cur
	next.gen, next.loaded, next.seen, next.empty, next.refused = cur.gen+1, true, rv, false, reason
	// The status in the read API answer changed, so stamp the page again; the brand on it rendered
	// before, so a failure here only keeps the page stamped with the answer before.
	if index, err := l.renderIndex(&next); err == nil {
		next.index = index
	}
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

// poll runs one refresh; refresh bounds it and logs failures.
func (l *brandLoader) poll(ctx context.Context) {
	_ = l.refresh(ctx)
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

// initBranding wires the loader when core-bff serves a UI (--branding-ui), then starts the
// background poller. Without a UI there is no loader and no service-account read; the settings API
// then reports only whether the stored brand is valid. The initial refresh runs before NewApp
// returns so the brand is served from the first request. A failed first read is logged only; polls
// keep trying while the default page is shown.
func (app *App) initBranding() error {
	ui, err := branding.ParseUI(app.config.BrandingUI)
	if err != nil {
		return fmt.Errorf("invalid --branding-ui: %w", err)
	}
	if ui == branding.UINone {
		app.logger.Info("branding off: no --branding-ui")
		return nil
	}
	if app.repositories == nil || app.repositories.BrandingSettings == nil {
		app.logger.Warn("branding off: no brand store")
		return nil
	}
	var page []byte
	if app.config.StaticAssetsDir != "" {
		page, err = os.ReadFile(path.Join(app.config.StaticAssetsDir, constants.IndexHTMLFileName))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read index.html for branding: %w", err)
		}
	}
	app.brands = newBrandLoader(branding.DefaultBrand, ui, app.repositories.BrandingSettings, page, app.logger)

	ctx, cancel := context.WithCancel(context.Background())
	app.brandsStop = cancel
	app.brands.base = ctx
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
