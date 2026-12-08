import { createHash, webcrypto } from 'crypto';
import { act, renderHook } from '@testing-library/react';
import {
  brandFileHash,
  createLiveBranding,
  DEFAULT_ICON_ATTR,
  LIVE_BRANDING_FIRST_CHECK_MS,
  LIVE_BRANDING_INTERVAL_MS,
  LIVE_BRANDING_MIN_GAP_MS,
  LIVE_BRANDING_REVISION_GUARD_MS,
  NO_BRAND,
  checkLiveBrandingNow,
  useLiveBranding,
  type LiveBranding,
} from '../liveBranding';
import type { PageBranding, PageBrandingStamp } from '../branding';

const API = '/core-bff/api/v1/branding/default';

/** Brand file contents by URL; each URL's ?v= is the hash of its bytes, as core-bff builds it. */
const contents = new Map<string, string>();
const fileUrl = (name: string, content: string) => {
  const v = createHash('sha256').update(content).digest('hex').slice(0, 16);
  const url = `/branding/default/${name}?v=${v}`;
  contents.set(url, content);
  return url;
};
const versionOf = (url: string) => new URL(url, 'http://localhost').searchParams.get('v') ?? '';

const OLD: PageBranding = {
  appName: 'Acme',
  logoLight: fileUrl('logo-light.svg', '<svg>acme light</svg>'),
  logoDark: fileUrl('logo-dark.svg', '<svg>acme dark</svg>'),
  favicon: fileUrl('favicon.svg', '<svg>acme icon</svg>'),
};
const NEW: PageBranding = {
  appName: 'Beta',
  logoLight: fileUrl('logo-light.svg', '<svg>beta light</svg>'),
  logoDark: fileUrl('logo-dark.svg', '<svg>beta dark</svg>'),
  favicon: fileUrl('favicon.svg', '<svg>beta icon</svg>'),
};

type FakeAnswer = { status: number; body?: unknown; etag?: string; bytes?: string };

const answer = ({ status, body, etag, bytes = '' }: FakeAnswer): Response =>
  ({
    status,
    ok: status >= 200 && status < 300,
    headers: { get: (name: string) => (name.toLowerCase() === 'etag' ? etag ?? null : null) },
    json: () => Promise.resolve(body),
    arrayBuffer: () => Promise.resolve(new TextEncoder().encode(bytes).buffer),
  } as unknown as Response);

/**
 * A brand file answer. By default the bytes are the ones its URL names and the ETag names that
 * version, as core-bff sends it; `served` sends the bytes of another file URL instead (with its
 * ETag), `etag: null` drops the header as a proxy might.
 */
const fileAnswer = (
  url: string,
  opts: { served?: string; etag?: string | null } = {},
): Response => {
  const source = opts.served ?? url;
  return answer({
    status: 200,
    bytes: contents.get(source),
    etag: opts.etag === null ? undefined : opts.etag ?? `"${versionOf(source)}"`,
  });
};

const brandAnswer = (page: PageBranding | undefined, etag: string, revision?: number) => ({
  status: 200,
  body: { status: { state: page ? 'Live' : 'None' }, page, revision },
  etag,
});

let visibility: DocumentVisibilityState = 'visible';
let now = 0;
let api: FakeAnswer;
let fetchFn: jest.Mock<Promise<Response>, [string, RequestInit?]>;

const apiCalls = () => fetchFn.mock.calls.filter(([url]) => url === API);

let subtle: SubtleCrypto | undefined;

const setUpPage = (
  initial: PageBranding | undefined,
  iconHref?: string,
  defaultHref?: string,
  stamp?: PageBrandingStamp,
) => {
  document.head.innerHTML = '';
  document.title = initial?.appName ?? 'Red Hat OpenShift AI';
  if (iconHref) {
    const link = document.createElement('link');
    link.rel = 'icon';
    link.setAttribute('href', iconHref);
    if (defaultHref) {
      link.setAttribute(DEFAULT_ICON_ATTR, defaultHref);
    }
    document.head.appendChild(link);
  }
  return createLiveBranding({
    initial,
    stamp,
    doc: document,
    fetchFn: fetchFn as unknown as typeof fetch,
    defaultTitle: 'Red Hat OpenShift AI',
    now: () => now,
    subtle,
  });
};

const iconHref = () => document.querySelector('link[rel~="icon"]')?.getAttribute('href');

beforeAll(() => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => visibility,
  });
});

beforeEach(() => {
  jest.useFakeTimers();
  visibility = 'visible';
  now = 100_000;
  subtle = webcrypto.subtle as SubtleCrypto;
  api = { status: 200, body: { status: { state: 'Live' }, page: OLD }, etag: '"e1"' };
  fetchFn = jest.fn((url: string) => Promise.resolve(url === API ? answer(api) : fileAnswer(url)));
});

afterEach(() => {
  jest.useRealTimers();
});

describe('createLiveBranding', () => {
  let live: LiveBranding;
  let stop: () => void;

  const startAt = (initial: PageBranding | undefined, icon?: string, defaultIcon?: string) => {
    live = setUpPage(initial, icon, defaultIcon);
    stop = live.start(API);
  };

  afterEach(() => stop());

  it('swaps logo, favicon and title when the API reports another brand', async () => {
    startAt(OLD, OLD.favicon, '/rhoai-favicon.svg');
    const listener = jest.fn();
    live.subscribe(listener);
    api = { status: 200, body: { status: { state: 'Live' }, page: NEW }, etag: '"e2"' };

    await live.check();

    expect(live.getBrand()).toEqual(NEW);
    expect(document.title).toBe('Beta');
    expect(iconHref()).toBe(NEW.favicon);
    expect(listener).toHaveBeenCalledTimes(1);
    // Every new file was loaded before the brand was applied.
    const fileUrls = fetchFn.mock.calls.map(([url]) => url).filter((url) => url !== API);
    expect(fileUrls).toEqual(expect.arrayContaining([NEW.logoLight, NEW.logoDark, NEW.favicon]));
  });

  it('keeps the stamped brand and sends If-None-Match once it knows the ETag', async () => {
    startAt(OLD, OLD.favicon);
    await live.check();
    expect(live.getBrand()).toBe(OLD);
    expect(apiCalls()[0][1]?.headers).toBeUndefined();

    api = { status: 304, etag: '"e1"' };
    await live.check();
    expect(apiCalls()[1][1]?.headers).toEqual({ 'If-None-Match': '"e1"' });
    expect(live.getBrand()).toBe(OLD);
    expect(document.title).toBe('Acme');
  });

  it('sends the stamped ETag on the first check, so a lagging replica catches up', async () => {
    live = setUpPage(OLD, OLD.favicon, undefined, { etag: '"e1"', revision: 4 });
    stop = live.start(API);
    api = { status: 304, etag: '"e1"' };
    await live.check();
    expect(apiCalls()[0][1]?.headers).toEqual({ 'If-None-Match': '"e1"' });
    expect(live.getBrand()).toBe(OLD);
  });

  it('refuses an older revision from load on, when the page is stamped with its revision', async () => {
    live = setUpPage(NEW, NEW.favicon, undefined, { etag: '"e2"', revision: 5 });
    stop = live.start(API);
    // Another replica has not loaded the brand this page was rendered with.
    now += 3_000;
    api = brandAnswer(OLD, '"e1"', 4);
    await live.check();
    expect(live.getBrand()).toBe(NEW);
    expect(document.title).toBe('Beta');
    expect(apiCalls().at(-1)?.[1]?.headers).toEqual({ 'If-None-Match': '"e2"' });

    // After the guard time, a lower revision is taken (a brand store that was recreated).
    now += LIVE_BRANDING_REVISION_GUARD_MS;
    await live.check();
    expect(live.getBrand()).toEqual(OLD);
  });

  it('corrects a page rendered by a replica that had not loaded the latest brand, at the first check', async () => {
    // The replica that rendered the page still served Acme (revision 4).
    live = setUpPage(OLD, OLD.favicon, undefined, { etag: '"e1"', revision: 4 });
    stop = live.start(API);
    api = brandAnswer(NEW, '"e2"', 5);
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_FIRST_CHECK_MS - 1);
    });
    expect(apiCalls()).toHaveLength(0);
    await act(async () => {
      jest.advanceTimersByTime(1);
    });
    expect(apiCalls()).toHaveLength(1);
    expect(apiCalls()[0][1]?.headers).toEqual({ 'If-None-Match': '"e1"' });
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
    expect(document.title).toBe('Beta');
  });

  it('runs the early first check once per page, not again when checks restart', async () => {
    live = setUpPage(OLD, OLD.favicon);
    stop = live.start(API);
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_FIRST_CHECK_MS);
    });
    expect(apiCalls()).toHaveLength(1);
    stop();
    stop = live.start(API);
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS - 1);
    });
    expect(apiCalls()).toHaveLength(1);
  });

  it('keeps the brand when a check fails or answers 404', async () => {
    startAt(OLD, OLD.favicon);
    const listener = jest.fn();
    live.subscribe(listener);
    for (const failing of [{ status: 404 }, { status: 500 }, { status: 401 }]) {
      api = failing;
      await live.check();
    }
    fetchFn.mockImplementationOnce(() => Promise.reject(new Error('offline')));
    await expect(live.check()).resolves.toBeUndefined();
    expect(live.getBrand()).toBe(OLD);
    expect(document.title).toBe('Acme');
    expect(iconHref()).toBe(OLD.favicon);
    expect(listener).not.toHaveBeenCalled();
  });

  it('keeps the brand when the answering pod has no page yet, and drops it only for "None"', async () => {
    startAt(OLD, OLD.favicon, '/rhoai-favicon.svg');
    for (const state of ['Loading', 'Invalid']) {
      api = { status: 200, body: { status: { state } }, etag: `"${state}"` };
      await live.check();
      expect(live.getBrand()).toBe(OLD);
    }
    api = { status: 200, body: { status: { state: 'None' } }, etag: '"none"' };
    await live.check();
    expect(live.getBrand()).toBeUndefined();
    expect(document.title).toBe('Red Hat OpenShift AI');
    expect(iconHref()).toBe('/rhoai-favicon.svg');
  });

  it('applies a brand to a page that loaded without one, keeping the build favicon as default', async () => {
    startAt(undefined, '/rhoai-favicon.svg');
    api = { status: 200, body: { status: { state: 'Live' }, page: NEW }, etag: '"e2"' };
    await live.check();
    expect(iconHref()).toBe(NEW.favicon);
    api = { status: 200, body: { status: { state: 'None' } }, etag: '"none"' };
    await live.check();
    expect(iconHref()).toBe('/rhoai-favicon.svg');
  });

  it('waits until every new file has the bytes its URL names, and tries again', async () => {
    startAt(OLD, OLD.favicon);
    api = { status: 200, body: { status: { state: 'Live' }, page: NEW }, etag: '"e2"' };
    // A pod that has not loaded the new brand answers the old favicon bytes under the new URL,
    // even with the ETag the new URL expects.
    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(
        url === API
          ? answer(api)
          : fileAnswer(
              url,
              url === NEW.favicon ? { served: OLD.favicon, etag: `"${versionOf(url)}"` } : {},
            ),
      ),
    );
    await live.check();
    expect(live.getBrand()).toBe(OLD);
    expect(document.title).toBe('Acme');

    // The next check asks again in full (the ETag is kept only once applied) and applies it.
    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(url === API ? answer(api) : fileAnswer(url)),
    );
    await live.check();
    expect(apiCalls().at(-1)?.[1]?.headers).toBeUndefined();
    expect(live.getBrand()).toEqual(NEW);
  });

  it('applies files with the right bytes when a proxy dropped or rewrote their ETags', async () => {
    startAt(OLD, OLD.favicon);
    api = brandAnswer(NEW, '"e2"');
    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(
        url === API
          ? answer(api)
          : fileAnswer(url, { etag: url === NEW.favicon ? null : 'W/"rewritten"' }),
      ),
    );
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
  });

  it('without SubtleCrypto, applies only files whose ETag names their version', async () => {
    subtle = undefined;
    startAt(OLD, OLD.favicon);
    api = brandAnswer(NEW, '"e2"');
    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(url === API ? answer(api) : fileAnswer(url, { etag: null })),
    );
    await live.check();
    expect(live.getBrand()).toBe(OLD);

    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(url === API ? answer(api) : fileAnswer(url)),
    );
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
  });

  it('does not go back to an older revision a lagging replica still serves', async () => {
    startAt(OLD, OLD.favicon);
    api = brandAnswer(OLD, '"e1"', 4);
    await live.check();

    // Pod A has the new brand.
    api = brandAnswer(NEW, '"e2"', 5);
    await live.check();
    expect(live.getBrand()).toEqual(NEW);

    // Pod B has not polled yet: a focus check reaches it within seconds.
    now += 3_000;
    api = brandAnswer(OLD, '"e1"', 4);
    const listener = jest.fn();
    live.subscribe(listener);
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
    expect(document.title).toBe('Beta');
    expect(iconHref()).toBe(NEW.favicon);
    expect(listener).not.toHaveBeenCalled();
    // The ETag of the brand shown is still the one sent.
    await live.check();
    expect(apiCalls().at(-1)?.[1]?.headers).toEqual({ 'If-None-Match': '"e2"' });

    // A brand with a higher revision is taken at once.
    api = brandAnswer(undefined, '"e3"', 6);
    await live.check();
    expect(live.getBrand()).toBeUndefined();
  });

  it('takes a lower revision once the guard time after a change is over', async () => {
    startAt(OLD, OLD.favicon);
    api = brandAnswer(NEW, '"e2"', 5);
    await live.check();
    // The brand store was recreated: its counter starts again.
    now += LIVE_BRANDING_REVISION_GUARD_MS;
    api = brandAnswer(OLD, '"e9"', 1);
    await live.check();
    expect(live.getBrand()).toEqual(OLD);
  });

  it('gives up a check that hangs, and checks again afterwards', async () => {
    jest.useRealTimers();
    live = createLiveBranding({
      initial: OLD,
      doc: document,
      fetchFn: fetchFn as unknown as typeof fetch,
      defaultTitle: 'Red Hat OpenShift AI',
      now: () => now,
      subtle,
      fetchTimeoutMs: 20,
    });
    stop = live.start(API);
    fetchFn.mockImplementationOnce(
      (_url: string, init?: RequestInit) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
        }),
    );
    await expect(live.check()).resolves.toBeUndefined();

    api = brandAnswer(NEW, '"e2"');
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
  });

  it('gives up a hanging check also where AbortSignal.timeout is missing', async () => {
    jest.useRealTimers();
    const original = AbortSignal.timeout;
    Object.defineProperty(AbortSignal, 'timeout', { configurable: true, value: undefined });
    try {
      live = createLiveBranding({
        initial: OLD,
        doc: document,
        fetchFn: fetchFn as unknown as typeof fetch,
        defaultTitle: 'Red Hat OpenShift AI',
        now: () => now,
        subtle,
        fetchTimeoutMs: 20,
      });
      stop = live.start(API);
      fetchFn.mockImplementationOnce(
        (_url: string, init?: RequestInit) =>
          new Promise<Response>((_resolve, reject) => {
            init?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
          }),
      );
      await expect(live.check()).resolves.toBeUndefined();
    } finally {
      Object.defineProperty(AbortSignal, 'timeout', { configurable: true, value: original });
    }
  });

  it('leaves a title a page set itself, and corrects one put back from before a change', async () => {
    startAt(OLD, OLD.favicon);
    // A page that saves the title on mount, sets its own, and puts the saved one back on unmount.
    const saved = document.title;
    document.title = 'Playground';

    api = brandAnswer(NEW, '"e2"');
    await live.check();
    expect(live.getBrand()).toEqual(NEW);
    expect(document.title).toBe('Playground');

    document.title = saved;
    expect(document.title).toBe('Acme');
    api = { status: 304, etag: '"e2"' };
    await live.check();
    expect(document.title).toBe('Beta');

    // A brand name used as a suffix or prefix is changed in place.
    document.title = 'Models - Beta';
    api = brandAnswer({ ...NEW, appName: 'Gamma' }, '"e3"');
    await live.check();
    expect(document.title).toBe('Models - Gamma');
    document.title = 'Beta | Settings';
    api = { status: 304, etag: '"e3"' };
    await live.check();
    expect(document.title).toBe('Gamma | Settings');
  });

  it('counts the callers of start and keeps checking until the last one stops', async () => {
    live = setUpPage(OLD, OLD.favicon);
    const stopFirst = live.start(API);
    const stopSecond = live.start(API);
    stop = () => undefined;
    stopFirst();
    stopFirst();
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS);
    });
    // The early first check and the first interval check.
    expect(apiCalls()).toHaveLength(2);

    stopSecond();
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS * 2);
    });
    await live.check();
    expect(apiCalls()).toHaveLength(2);
  });

  it('checks every 30 seconds only while the tab is visible', async () => {
    startAt(OLD, OLD.favicon);
    visibility = 'hidden';
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS * 3);
    });
    expect(apiCalls()).toHaveLength(0);

    visibility = 'visible';
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS);
    });
    expect(apiCalls()).toHaveLength(1);
  });

  it('checks at once when the tab becomes visible or gets focus, at most every 2 seconds', async () => {
    startAt(OLD, OLD.favicon);
    visibility = 'hidden';
    document.dispatchEvent(new Event('visibilitychange'));
    expect(apiCalls()).toHaveLength(0);

    visibility = 'visible';
    document.dispatchEvent(new Event('visibilitychange'));
    expect(apiCalls()).toHaveLength(1);
    await live.check();

    window.dispatchEvent(new Event('focus'));
    expect(apiCalls()).toHaveLength(2);
    now += LIVE_BRANDING_MIN_GAP_MS;
    await live.check();
    window.dispatchEvent(new Event('focus'));
    expect(apiCalls()).toHaveLength(4);
  });

  it('runs a check asked for during a check once more afterwards', async () => {
    startAt(OLD, OLD.favicon);
    const first = live.check();
    api = { status: 200, body: { status: { state: 'Live' }, page: NEW }, etag: '"e2"' };
    const second = live.check();
    await first;
    await second;
    expect(apiCalls()).toHaveLength(2);
    expect(live.getBrand()).toEqual(NEW);
  });

  it('stops checking when stopped', async () => {
    startAt(OLD, OLD.favicon);
    stop();
    await act(async () => {
      jest.advanceTimersByTime(LIVE_BRANDING_INTERVAL_MS * 2);
    });
    window.dispatchEvent(new Event('focus'));
    await live.check();
    expect(apiCalls()).toHaveLength(0);
  });
});

describe('useLiveBranding', () => {
  it('returns NO_BRAND, not undefined, for a page without a stamped brand', () => {
    const { result } = renderHook(() => useLiveBranding());
    expect(result.current).toBe(NO_BRAND);
  });

  it('does nothing when no page started updates', async () => {
    await expect(checkLiveBrandingNow()).resolves.toBeUndefined();
  });
});

describe('brandFileHash', () => {
  it('is the first 16 hex characters of the SHA-256, as core-bff puts it in ?v=', async () => {
    const bytes = new TextEncoder().encode('<svg/>');
    await expect(brandFileHash(webcrypto.subtle as SubtleCrypto, bytes.buffer)).resolves.toBe(
      createHash('sha256').update('<svg/>').digest('hex').slice(0, 16),
    );
  });
});
