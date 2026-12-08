import * as React from 'react';
import {
  PAGE_BRANDING,
  PAGE_BRANDING_STAMP,
  PRODUCT_IDENTITY_NAME,
  type PageBranding,
  type PageBrandingStamp,
  toPageBranding,
} from './branding';

/**
 * Live brand for open pages (RHAISTRAT-3163 proof of concept), shared by the dashboard and the MaaS
 * portal.
 *
 * The first paint stays server-side: core-bff stamps the brand into index.html and the page starts
 * from that. Next to the brand it stamps the ETag of the read API answer the page was rendered
 * from and the stored brand's revision, so the first check already sends If-None-Match and the
 * revision guard below holds from load. While the tab is visible it asks core-bff's brand read API
 * LIVE_BRANDING_FIRST_CHECK_MS after start, then about every 30 seconds, and right away when the
 * tab becomes visible or gets focus; hidden tabs do not ask. The early first check corrects a page
 * that a replica rendered before it loaded the latest brand. An unchanged brand costs a 304. A
 * failed or slow check keeps what the tab shows; every check gives up after
 * LIVE_BRANDING_FETCH_TIMEOUT_MS.
 *
 * A new brand is applied only after every new file (logos, favicon) has loaded and its bytes are
 * the version its URL names: `?v=` is the first 16 hex characters of the file's SHA-256, and the
 * page hashes what it got. So a tab never shows an old picture under a new URL, whatever a proxy
 * does to the headers. Hashing needs SubtleCrypto, which browsers offer only in secure contexts
 * (https, localhost). Without it a file counts as verified only when its ETag names the version
 * of its URL; a file without that ETag is not applied and is tried again on the next check.
 *
 * Replicas load a new brand a few seconds apart, so a check can reach one that still serves the
 * brand the tab just replaced. The answer carries the stored brand's revision (a save counter), and
 * for LIVE_BRANDING_REVISION_GUARD_MS after a change (or after load, from the stamped revision) the
 * tab does not take a brand with a lower revision. After that it takes what the server says, so a
 * brand store that was recreated (its counter back at 0) still reaches open tabs. A page loaded
 * without a brand has no stamp: its first check sends no If-None-Match and it has no revision
 * until an answer tells it one.
 *
 * The tab title is the brand's name. The store changes it only when it still shows a name the store
 * set, alone or as the prefix or suffix of a page's own title, so a page that sets its own title
 * keeps it; a title that a page put back from before a change is corrected on the next check.
 */

/** How often a visible tab asks for the served brand. */
export const LIVE_BRANDING_INTERVAL_MS = 30_000;
/**
 * When a visible tab first asks after start: a little over the 5 seconds core-bff replicas take
 * between brand reads, so the replica that rendered the page has read the latest brand by then.
 */
export const LIVE_BRANDING_FIRST_CHECK_MS = 6_000;
/** Least time between two checks that focus or visibility changes start. */
export const LIVE_BRANDING_MIN_GAP_MS = 2_000;
/** A check (the brand answer and its files) that takes longer than this is given up. */
export const LIVE_BRANDING_FETCH_TIMEOUT_MS = 10_000;
/** How long after a change the tab refuses a brand with a lower revision. */
export const LIVE_BRANDING_REVISION_GUARD_MS = 60_000;
/** Attribute core-bff puts on its favicon link to keep the build's own favicon href. */
export const DEFAULT_ICON_ATTR = 'data-default-href';

type BrandAnswer = { page?: unknown; status?: { state?: unknown }; revision?: unknown };

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const BRAND_FILE_KEYS = ['logoLight', 'logoDark', 'favicon'] as const;

const samePage = (a: PageBranding | undefined, b: PageBranding | undefined): boolean =>
  (['appName', 'aboutText', ...BRAND_FILE_KEYS] as const).every((key) => a?.[key] === b?.[key]);

/** What an answer of the read API means for the tab: a brand, the default look, or keep. */
const KEEP = Symbol('keep');
const brandFromAnswer = ({ page, status }: BrandAnswer): PageBranding | undefined | typeof KEEP => {
  if (page !== undefined) {
    return toPageBranding(page) ?? KEEP;
  }
  // No page: only "None" (no brand stored) means the default look. A replica that is still loading,
  // or that started while the stored brand was invalid, also has no page; the tab keeps its brand.
  return isRecord(status) && status.state === 'None' ? undefined : KEEP;
};

const revisionOf = ({ revision }: BrandAnswer): number | undefined =>
  typeof revision === 'number' && Number.isSafeInteger(revision) && revision >= 0
    ? revision
    : undefined;

/** The first 16 hex characters of the SHA-256 of bytes, as core-bff puts it in `?v=`. */
export const brandFileHash = async (subtle: SubtleCrypto, bytes: ArrayBuffer): Promise<string> => {
  const digest = new Uint8Array(await subtle.digest('SHA-256', bytes));
  return Array.from(digest.subarray(0, 8), (b) => b.toString(16).padStart(2, '0')).join('');
};

/** An abort signal that fires after ms, and a function that releases its timer. */
const timeoutSignal = (ms: number): { signal: AbortSignal; release: () => void } => {
  // Older browsers lack AbortSignal.timeout.
  if (typeof AbortSignal.timeout === 'function') {
    return { signal: AbortSignal.timeout(ms), release: () => undefined };
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), ms);
  return { signal: controller.signal, release: () => clearTimeout(timer) };
};

/** Replaces the brand name `from` with `to` in a title that is that name or has it as prefix or suffix. */
const TITLE_SEPARATORS = [' - ', ' | '];
const retitle = (title: string, from: string, to: string): string | undefined => {
  if (title === from) {
    return to;
  }
  for (const sep of TITLE_SEPARATORS) {
    if (title.endsWith(`${sep}${from}`)) {
      return `${title.slice(0, -from.length)}${to}`;
    }
    if (title.startsWith(`${from}${sep}`)) {
      return `${to}${title.slice(from.length)}`;
    }
  }
  return undefined;
};

export type LiveBrandingEnv = {
  /** The brand stamped into the page at load. */
  initial: PageBranding | undefined;
  /** The read API answer the page was rendered from, stamped next to the brand. */
  stamp?: PageBrandingStamp;
  doc: Document;
  fetchFn: typeof fetch;
  /** Tab title without a brand: the build's product name. */
  defaultTitle: string;
  now: () => number;
  /** Hashes brand files; undefined outside secure contexts (see above). */
  subtle: SubtleCrypto | undefined;
  /** Overrides LIVE_BRANDING_FETCH_TIMEOUT_MS (tests). */
  fetchTimeoutMs?: number;
};

export type LiveBranding = {
  getBrand: () => PageBranding | undefined;
  subscribe: (listener: () => void) => () => void;
  /** Asks for the served brand now and applies it when it changed. Never rejects. */
  check: () => Promise<void>;
  /**
   * Starts checking `url` while the tab is visible; returns a function that stops it. Callers are
   * counted: checks go on until every caller has stopped, against the URL of the latest one.
   */
  start: (url: string, intervalMs?: number) => () => void;
};

export const createLiveBranding = (env: LiveBrandingEnv): LiveBranding => {
  const { doc, fetchFn, subtle } = env;
  const fetchTimeoutMs = env.fetchTimeoutMs ?? LIVE_BRANDING_FETCH_TIMEOUT_MS;
  let brand = env.initial;
  let etag = env.stamp?.etag;
  // Revision of the brand shown, from the stamp or once an answer told it; when the shown brand
  // last changed (load counts as a change).
  let revision = env.stamp?.revision;
  let changedAt = env.now();
  // The first check after start is still to come; it runs once per page.
  let firstCheckDue = true;
  let inFlight: Promise<void> | undefined;
  let again = false;
  let lastStart = 0;
  const listeners = new Set<() => void>();
  // URLs of the callers of start that have not stopped, oldest first.
  const starts: string[] = [];
  let stopTimers: (() => void) | undefined;

  const titleOf = (b: PageBranding | undefined) => b?.appName || env.defaultTitle;
  // Names this store showed before the current one; a title that still carries one is corrected.
  const oldTitles = new Set<string>();

  const fixTitle = () => {
    const shown = titleOf(brand);
    for (const old of oldTitles) {
      const next = old !== shown ? retitle(doc.title, old, shown) : undefined;
      if (next !== undefined) {
        doc.title = next;
        return;
      }
    }
  };

  const iconLink = (): HTMLLinkElement | null => doc.querySelector('link[rel~="icon"]');
  // The build's favicon: core-bff keeps it on the link it replaced; an unbranded favicon link is it.
  const defaultIcon: string | undefined = (() => {
    const link = iconLink();
    const kept = link?.getAttribute(DEFAULT_ICON_ATTR);
    if (kept) {
      return kept;
    }
    return env.initial?.favicon ? undefined : link?.getAttribute('href') ?? undefined;
  })();

  const applyToDocument = (prev: PageBranding | undefined, next: PageBranding | undefined) => {
    const prevTitle = titleOf(prev);
    const nextTitle = titleOf(next);
    if (prevTitle !== nextTitle) {
      oldTitles.add(prevTitle);
      oldTitles.delete(nextTitle);
    }
    fixTitle();
    const icon = next?.favicon ?? defaultIcon;
    const link = iconLink();
    if (!icon) {
      link?.remove();
    } else if (link) {
      link.setAttribute('href', icon);
    } else {
      const created = doc.createElement('link');
      created.rel = 'icon';
      created.href = icon;
      doc.head.appendChild(created);
    }
  };

  // Loads each new file and checks that its bytes are the version its URL names. The loads also
  // fill the browser cache, so the logo and favicon show without a second download.
  const fileReady = async (fileUrl: string, signal: AbortSignal): Promise<boolean> => {
    const res = await fetchFn(fileUrl, { credentials: 'same-origin', signal });
    if (!res.ok) {
      return false;
    }
    const bytes = await res.arrayBuffer();
    const want = new URL(fileUrl, doc.baseURI).searchParams.get('v');
    if (!want) {
      return true;
    }
    if (subtle) {
      return (await brandFileHash(subtle, bytes)) === want;
    }
    return res.headers.get('ETag')?.replace(/^W\//, '') === `"${want}"`;
  };

  const filesReady = async (next: PageBranding | undefined, signal: AbortSignal) => {
    const urls = BRAND_FILE_KEYS.map((key) => next?.[key]).filter(
      (u): u is string => !!u && !BRAND_FILE_KEYS.some((key) => brand?.[key] === u),
    );
    const results = await Promise.all(urls.map((u) => fileReady(u, signal)));
    return results.every(Boolean);
  };

  const checkOnce = async (target: string, signal: AbortSignal) => {
    const res = await fetchFn(target, {
      credentials: 'same-origin',
      cache: 'no-store',
      headers: etag ? { 'If-None-Match': etag } : undefined,
      signal,
    });
    if (res.status === 304 || !res.ok) {
      return;
    }
    const body: unknown = await res.json();
    if (!isRecord(body)) {
      return;
    }
    const answer: BrandAnswer = body;
    const next = brandFromAnswer(answer);
    const nextRevision = revisionOf(answer);
    const tag = res.headers.get('ETag') ?? undefined;
    // A replica that has not loaded the brand this tab took from another one yet.
    if (
      nextRevision !== undefined &&
      revision !== undefined &&
      nextRevision < revision &&
      env.now() - changedAt < LIVE_BRANDING_REVISION_GUARD_MS
    ) {
      return;
    }
    if (next === KEEP || samePage(brand, next)) {
      etag = tag;
      revision = nextRevision ?? revision;
      return;
    }
    // The ETag is kept only once the brand is applied, so a failed file load is tried again.
    if (!(await filesReady(next, signal))) {
      return;
    }
    const prev = brand;
    brand = next;
    etag = tag;
    revision = nextRevision;
    changedAt = env.now();
    applyToDocument(prev, next);
    listeners.forEach((listener) => listener());
  };

  const currentUrl = (): string | undefined => starts.at(-1);

  const check = (): Promise<void> => {
    const target = currentUrl();
    if (!target) {
      return Promise.resolve();
    }
    if (inFlight) {
      // A check asked for during a check (for example right after a save) runs once more after it.
      again = true;
      return inFlight;
    }
    // Read through a function: `again` changes while checkOnce awaits.
    const askedAgain = () => again;
    inFlight = (async () => {
      do {
        again = false;
        const { signal, release } = timeoutSignal(fetchTimeoutMs);
        try {
          await checkOnce(target, signal);
        } catch {
          // A failed or timed-out check keeps what the tab shows.
        } finally {
          release();
        }
        // Also after a 304: a page may have put back a title from before a change.
        fixTitle();
      } while (askedAgain());
    })().finally(() => {
      inFlight = undefined;
    });
    return inFlight;
  };

  const startTimers = (intervalMs: number) => {
    const win = doc.defaultView;
    const visible = () => doc.visibilityState === 'visible';
    const checkSoon = () => {
      if (visible() && env.now() - lastStart >= LIVE_BRANDING_MIN_GAP_MS) {
        lastStart = env.now();
        check();
      }
    };
    const checkIfVisible = () => {
      if (visible()) {
        lastStart = env.now();
        check();
      }
    };
    const first = firstCheckDue
      ? win?.setTimeout(() => {
          firstCheckDue = false;
          checkIfVisible();
        }, Math.min(LIVE_BRANDING_FIRST_CHECK_MS, intervalMs))
      : undefined;
    const timer = win?.setInterval(checkIfVisible, intervalMs);
    doc.addEventListener('visibilitychange', checkSoon);
    win?.addEventListener('focus', checkSoon);
    return () => {
      if (first !== undefined) {
        win?.clearTimeout(first);
      }
      if (timer !== undefined) {
        win?.clearInterval(timer);
      }
      doc.removeEventListener('visibilitychange', checkSoon);
      win?.removeEventListener('focus', checkSoon);
    };
  };

  const start = (target: string, intervalMs = LIVE_BRANDING_INTERVAL_MS) => {
    starts.push(target);
    if (!stopTimers) {
      stopTimers = startTimers(intervalMs);
    }
    let stopped = false;
    return () => {
      if (stopped) {
        return;
      }
      stopped = true;
      starts.splice(starts.lastIndexOf(target), 1);
      if (starts.length === 0) {
        stopTimers?.();
        stopTimers = undefined;
      }
    };
  };

  return {
    getBrand: () => brand,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    check,
    start,
  };
};

const pageLiveBranding: LiveBranding | undefined =
  typeof document === 'undefined'
    ? undefined
    : createLiveBranding({
        initial: PAGE_BRANDING,
        stamp: PAGE_BRANDING_STAMP,
        doc: document,
        fetchFn: (...args) => fetch(...args),
        defaultTitle: PRODUCT_IDENTITY_NAME,
        now: () => Date.now(),
        // Browsers define crypto.subtle only in secure contexts; elsewhere it is undefined.
        subtle: typeof crypto === 'undefined' ? undefined : crypto.subtle,
      });

const noSubscription = () => () => undefined;

/**
 * "No brand" as useLiveBranding returns it. An object, not undefined: the branding helpers
 * (getBrandLogo, getDisplayProductName, brandOr) fall back to the stamped brand when given
 * undefined, which would bring a removed brand back.
 */
export const NO_BRAND: PageBranding = Object.freeze({});

/** The brand this page shows now: the stamped one until a check finds another. */
export const useLiveBranding = (): PageBranding =>
  React.useSyncExternalStore(
    pageLiveBranding?.subscribe ?? noSubscription,
    () => pageLiveBranding?.getBrand() ?? NO_BRAND,
    () => PAGE_BRANDING ?? NO_BRAND,
  );

/**
 * Keeps this page's brand current while it is mounted: `url` is the core-bff brand read API as
 * this UI reaches it.
 */
export const useLiveBrandingUpdates = (url: string): void => {
  React.useEffect(() => pageLiveBranding?.start(url), [url]);
};

/** Asks for the served brand now, for a page that just saved or reset it. */
export const checkLiveBrandingNow = (): Promise<void> =>
  pageLiveBranding?.check() ?? Promise.resolve();
