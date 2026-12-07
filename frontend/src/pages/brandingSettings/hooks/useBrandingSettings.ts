import * as React from 'react';
import { BrandingApiError, getBrandingSettings } from '#~/services/brandingSettingsService';
import {
  BRANDING_POLL_INTERVAL_MS,
  BRANDING_POLL_MAX_ATTEMPTS,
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
  /**
   * Polling stopped: BRANDING_POLL_MAX_ATTEMPTS polls in a row stayed Loading or failed. The page
   * says it could not check and offers retryCheck.
   */
  checkStopped: boolean;
  /** Starts checking again after polling stopped. */
  retryCheck: () => void;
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
 * Loads stored branding and polls while core-bff has not loaded the stored version yet (Loading),
 * which takes a few seconds. Once data has loaded successfully, a failed GET retains the cached
 * settings and retries with increasing delays. After maxAttempts polls in a row without a settled
 * status, polling stops until retryCheck.
 */
const useBrandingSettings = (
  pollInterval = BRANDING_POLL_INTERVAL_MS,
  maxAttempts = BRANDING_POLL_MAX_ATTEMPTS,
): UseBrandingSettings => {
  const [settings, setSettingsState] = React.useState<BrandingSettings>();
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState<BrandingApiError>();
  const [failedPolls, setFailedPolls] = React.useState(0);
  // Responses in a row that were Loading or failed; reset by a settled status, a save or retryCheck.
  const [unsettledPolls, setUnsettledPolls] = React.useState(0);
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
      setUnsettledPolls((n) => (result.status.state === 'Loading' ? n + 1 : 0));
      setLoaded(true);
      return result;
    } catch (e) {
      if (controller.signal.aborted) {
        return undefined;
      }
      if (hasSettingsRef.current) {
        // When refresh fails, the form still shows the last values.
        setFailedPolls((n) => n + 1);
        setUnsettledPolls((n) => n + 1);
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
    setUnsettledPolls(0);
    setLoaded(true);
  }, []);

  const retryCheck = React.useCallback(() => {
    setUnsettledPolls(0);
    refresh();
  }, [refresh]);

  React.useEffect(() => {
    refresh();
    return () => abortRef.current?.abort();
  }, [refresh]);

  const unsettled = settings?.status.state === 'Loading' || failedPolls > 0;
  const checkStopped = unsettled && unsettledPolls >= maxAttempts;
  const shouldPoll = unsettled && !checkStopped;
  const delay = getBrandingPollDelay(failedPolls, pollInterval);
  React.useEffect(() => {
    if (!shouldPoll) {
      return undefined;
    }
    const timer = setTimeout(() => {
      refresh();
    }, delay);
    return () => clearTimeout(timer);
    // `settings`, `failedPolls` and `unsettledPolls` in the dependency list so each poll result
    // starts a new timer
  }, [shouldPoll, settings, failedPolls, unsettledPolls, delay, refresh]);

  return React.useMemo(
    () => ({
      settings,
      loaded,
      error,
      notAvailable: error?.status === 404,
      refreshFailed: failedPolls > 0 && !checkStopped,
      checkStopped,
      retryCheck,
      refresh,
      setSettings,
    }),
    [settings, loaded, error, failedPolls, checkStopped, retryCheck, refresh, setSettings],
  );
};

export default useBrandingSettings;
