import { act, renderHook } from '@testing-library/react';
import {
  createLiveBranding,
  DEFAULT_ICON_ATTR,
  LIVE_BRANDING_INTERVAL_MS,
  LIVE_BRANDING_MIN_GAP_MS,
  NO_BRAND,
  checkLiveBrandingNow,
  useLiveBranding,
  type LiveBranding,
} from '../liveBranding';
import type { PageBranding } from '../branding';

const API = '/core-bff/api/v1/branding/default';
const OLD: PageBranding = {
  appName: 'Acme',
  logoLight: '/branding/default/logo-light.svg?v=aaaa',
  logoDark: '/branding/default/logo-dark.svg?v=aaaa',
  favicon: '/branding/default/favicon.svg?v=aaaa',
};
const NEW: PageBranding = {
  appName: 'Beta',
  logoLight: '/branding/default/logo-light.svg?v=bbbb',
  logoDark: '/branding/default/logo-dark.svg?v=bbbb',
  favicon: '/branding/default/favicon.svg?v=cccc',
};

type FakeAnswer = { status: number; body?: unknown; etag?: string };

const answer = ({ status, body, etag }: FakeAnswer): Response =>
  ({
    status,
    ok: status >= 200 && status < 300,
    headers: { get: (name: string) => (name.toLowerCase() === 'etag' ? etag ?? null : null) },
    json: () => Promise.resolve(body),
    blob: () => Promise.resolve(new Blob(['x'])),
  } as unknown as Response);

/** A file answer whose ETag names the version in the URL, as core-bff sends it. */
const fileAnswer = (url: string, served?: string): Response =>
  answer({
    status: 200,
    etag: `"${served ?? new URL(url, 'http://localhost').searchParams.get('v') ?? ''}"`,
  });

let visibility: DocumentVisibilityState = 'visible';
let now = 0;
let api: FakeAnswer;
let fetchFn: jest.Mock<Promise<Response>, [string, RequestInit?]>;

const apiCalls = () => fetchFn.mock.calls.filter(([url]) => url === API);

const setUpPage = (initial: PageBranding | undefined, iconHref?: string, defaultHref?: string) => {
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
    doc: document,
    fetchFn: fetchFn as unknown as typeof fetch,
    defaultTitle: 'Red Hat OpenShift AI',
    now: () => now,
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

  it('waits until every new file is served in the version its URL names', async () => {
    startAt(OLD, OLD.favicon);
    api = { status: 200, body: { status: { state: 'Live' }, page: NEW }, etag: '"e2"' };
    // A pod that has not loaded the new brand answers the old favicon bytes.
    fetchFn.mockImplementation((url: string) =>
      Promise.resolve(
        url === API ? answer(api) : fileAnswer(url, url === NEW.favicon ? 'aaaa' : undefined),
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
