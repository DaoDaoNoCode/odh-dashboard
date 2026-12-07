import * as React from 'react';
import { BrandingApiError, getBrandingSettings } from '#~/services/brandingSettingsService';
import {
  BRANDING_POLL_INTERVAL_MS,
  BRANDING_POLL_MAX_INTERVAL_MS,
} from '#~/pages/brandingSettings/const';
import { BrandingSettings } from '#~/pages/brandingSettings/types';

export type UseBrandingSettings = {
  settings: BrandingSettings | undefined;
  loaded: boolean;
  /** Populated when the initial fetch fails; after that, errors retain the previous settings. */
  error: BrandingApiError | undefined;
  /** True when the first GET is 404, indicating this platform exposes no branding API. */
  notAvailable: boolean;
  /** Raised once load has succeeded and a subsequent refresh fails; drops after the next OK response. */
  refreshFailed: boolean;
  refresh: () => Promise<BrandingSettings | undefined>;
  /** Writes the save response into local state, skipping an extra GET. */
  setSettings: (settings: BrandingSettings) => void;
};

/** Milliseconds until the next poll—starts at the base interval, doubles with each back-to-back failure, never above the max. */
export const getBrandingPollDelay = (
  failedPolls: number,
  pollInterval: number,
  maxInterval: number = BRANDING_POLL_MAX_INTERVAL_MS,
): number =>
  failedPolls <= 1 ? pollInterval : Math.min(pollInterval * 2 ** (failedPolls - 1), maxInterval);

/**
 * Loads stored branding and polls while the operator applies it (Pending, then Restarting).
 * Once data has loaded successfully, a failed GET retains the cached settings and retries with increasing delays.
 */
const useBrandingSettings = (pollInterval = BRANDING_POLL_INTERVAL_MS): UseBrandingSettings => {
  const [settings, setSettingsState] = React.useState<BrandingSettings>();
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState<BrandingApiError>();
  const [failedPolls, setFailedPolls] = React.useState(0);
  const hasSettingsRef = React.useRef(false);
  const abortRef = React.useRef<AbortController>();

  const refresh = React.useCallback(async (): Promise<BrandingSettings | undefined> => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const result = await getBrandingSettings(controller.signal);
      if (controller.signal.aborted) {
        return undefined;
      }
      hasSettingsRef.current = true;
      setSettingsState(result);
      setError(undefined);
      setFailedPolls(0);
      setLoaded(true);
      return result;
    } catch (e) {
      if (controller.signal.aborted) {
        return undefined;
      }
      if (hasSettingsRef.current) {
        // When refresh fails (for instance a Pod restart mid-apply), the form still shows the last values.
        setFailedPolls((n) => n + 1);
      } else {
        setError(e instanceof BrandingApiError ? e : new BrandingApiError(String(e)));
      }
      setLoaded(true);
      return undefined;
    }
  }, []);

  const setSettings = React.useCallback((next: BrandingSettings) => {
    abortRef.current?.abort();
    hasSettingsRef.current = true;
    setSettingsState(next);
    setError(undefined);
    setFailedPolls(0);
    setLoaded(true);
  }, []);

  React.useEffect(() => {
    refresh();
    return () => abortRef.current?.abort();
  }, [refresh]);

  const state = settings?.status.state;
  const isApplying = state === 'Pending' || state === 'Restarting';
  const shouldPoll = isApplying || failedPolls > 0;
  const delay = getBrandingPollDelay(failedPolls, pollInterval);
  React.useEffect(() => {
    if (!shouldPoll) {
      return undefined;
    }
    const timer = setTimeout(() => {
      refresh();
    }, delay);
    return () => clearTimeout(timer);
    // `settings` and `failedPolls` in the dependency list so each poll result starts a new timer
  }, [shouldPoll, settings, failedPolls, delay, refresh]);

  return React.useMemo(
    () => ({
      settings,
      loaded,
      error,
      notAvailable: error?.status === 404,
      refreshFailed: failedPolls > 0,
      refresh,
      setSettings,
    }),
    [settings, loaded, error, failedPolls, refresh, setSettings],
  );
};

export default useBrandingSettings;
