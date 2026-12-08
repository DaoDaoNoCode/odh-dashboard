import * as React from 'react';
import {
  PAGE_BRANDING,
  PRODUCT_IDENTITY_NAME,
  type PageBranding,
  toPageBranding,
} from './branding';

/**
 * Live brand for open pages (RHAISTRAT-3163 proof of concept), shared by the dashboard and the MaaS
 * portal.
 *
 * The first paint stays server-side: core-bff stamps the brand into index.html and the page starts
 * from that. While the tab is visible it asks core-bff's brand read API about every 30 seconds,
 * and right away when the tab becomes visible or gets focus; hidden tabs do not ask. The answer
 * carries an ETag, so an unchanged brand costs a 304. A new brand is applied only after every new
 * file (logos, favicon) has loaded and the server's ETag says it is the version the URL asks for,
 * so a tab never shows an old picture under a new URL. A failed check keeps what the tab shows.
 */

/** How often a visible tab asks for the served brand. */
export const LIVE_BRANDING_INTERVAL_MS = 30_000;
/** Least time between two checks that focus or visibility changes start. */
export const LIVE_BRANDING_MIN_GAP_MS = 2_000;
/** Attribute core-bff puts on its favicon link to keep the build's own favicon href. */
export const DEFAULT_ICON_ATTR = 'data-default-href';

type BrandAnswer = { page?: unknown; status?: { state?: unknown } };

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const BRAND_FILE_KEYS = ['logoLight', 'logoDark', 'favicon'] as const;

const samePage = (a: PageBranding | undefined, b: PageBranding | undefined): boolean =>
  (['appName', 'aboutText', ...BRAND_FILE_KEYS] as const).every((key) => a?.[key] === b?.[key]);

/** What an answer of the read API means for the tab: a brand, the default look, or keep. */
const KEEP = Symbol('keep');
const brandFromAnswer = (answer: unknown): PageBranding | undefined | typeof KEEP => {
  if (!isRecord(answer)) {
    return KEEP;
  }
  const { page, status }: BrandAnswer = answer;
  if (page !== undefined) {
    return toPageBranding(page) ?? KEEP;
  }
  // No page: only "None" (no brand stored) means the default look. A replica that is still loading,
  // or that started while the stored brand was invalid, also has no page; the tab keeps its brand.
  return isRecord(status) && status.state === 'None' ? undefined : KEEP;
};

export type LiveBrandingEnv = {
  /** The brand stamped into the page at load. */
  initial: PageBranding | undefined;
  doc: Document;
  fetchFn: typeof fetch;
  /** Tab title without a brand: the build's product name. */
  defaultTitle: string;
  now: () => number;
};

export type LiveBranding = {
  getBrand: () => PageBranding | undefined;
  subscribe: (listener: () => void) => () => void;
  /** Asks for the served brand now and applies it when it changed. Never rejects. */
  check: () => Promise<void>;
  /** Starts checking `url` while the tab is visible; returns a function that stops it. */
  start: (url: string, intervalMs?: number) => () => void;
};

export const createLiveBranding = (env: LiveBrandingEnv): LiveBranding => {
  const { doc, fetchFn } = env;
  let brand = env.initial;
  let etag: string | undefined;
  let url: string | undefined;
  let inFlight: Promise<void> | undefined;
  let again = false;
  let lastStart = 0;
  const listeners = new Set<() => void>();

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

  const applyToDocument = (next: PageBranding | undefined) => {
    doc.title = next?.appName || env.defaultTitle;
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

  // Loads each new file and checks that the server sent the version its URL asks for (the ETag of
  // a brand file is its hash, the URL's ?v=). The loads also fill the browser cache, so the logo
  // and favicon show without a second download.
  const filesReady = async (next: PageBranding | undefined): Promise<boolean> => {
    const urls = BRAND_FILE_KEYS.map((key) => next?.[key]).filter(
      (u): u is string => !!u && !BRAND_FILE_KEYS.some((key) => brand?.[key] === u),
    );
    const results = await Promise.all(
      urls.map(async (fileUrl) => {
        const res = await fetchFn(fileUrl, { credentials: 'same-origin' });
        if (!res.ok) {
          return false;
        }
        await res.blob();
        const want = new URL(fileUrl, doc.baseURI).searchParams.get('v');
        const got = res.headers.get('ETag');
        // Without an ETag (a proxy dropped it) the ok answer is taken as is.
        return !want || !got || got.replace(/^W\//, '') === `"${want}"`;
      }),
    );
    return results.every(Boolean);
  };

  const checkOnce = async (target: string) => {
    const res = await fetchFn(target, {
      credentials: 'same-origin',
      cache: 'no-store',
      headers: etag ? { 'If-None-Match': etag } : undefined,
    });
    if (res.status === 304 || !res.ok) {
      return;
    }
    const next = brandFromAnswer(await res.json());
    const tag = res.headers.get('ETag') ?? undefined;
    if (next === KEEP || samePage(brand, next)) {
      etag = tag;
      return;
    }
    // The ETag is kept only once the brand is applied, so a failed file load is tried again.
    if (!(await filesReady(next))) {
      return;
    }
    brand = next;
    etag = tag;
    applyToDocument(next);
    listeners.forEach((listener) => listener());
  };

  const check = (): Promise<void> => {
    if (!url) {
      return Promise.resolve();
    }
    if (inFlight) {
      // A check asked for during a check (for example right after a save) runs once more after it.
      again = true;
      return inFlight;
    }
    const target = url;
    // Read through a function: `again` changes while checkOnce awaits.
    const askedAgain = () => again;
    inFlight = (async () => {
      do {
        again = false;
        await checkOnce(target).catch(() => undefined);
      } while (askedAgain());
    })().finally(() => {
      inFlight = undefined;
    });
    return inFlight;
  };

  const start = (target: string, intervalMs = LIVE_BRANDING_INTERVAL_MS) => {
    url = target;
    const win = doc.defaultView;
    const visible = () => doc.visibilityState === 'visible';
    const checkSoon = () => {
      if (visible() && env.now() - lastStart >= LIVE_BRANDING_MIN_GAP_MS) {
        lastStart = env.now();
        check();
      }
    };
    const timer = win?.setInterval(() => {
      if (visible()) {
        lastStart = env.now();
        check();
      }
    }, intervalMs);
    doc.addEventListener('visibilitychange', checkSoon);
    win?.addEventListener('focus', checkSoon);
    return () => {
      if (timer !== undefined) {
        win?.clearInterval(timer);
      }
      doc.removeEventListener('visibilitychange', checkSoon);
      win?.removeEventListener('focus', checkSoon);
      if (url === target) {
        url = undefined;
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
        doc: document,
        fetchFn: (...args) => fetch(...args),
        defaultTitle: PRODUCT_IDENTITY_NAME,
        now: () => Date.now(),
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
