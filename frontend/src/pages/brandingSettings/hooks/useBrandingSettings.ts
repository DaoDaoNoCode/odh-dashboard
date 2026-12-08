import * as React from 'react';
import { BrandingApiError, getBrandingSettings } from '#~/services/brandingSettingsService';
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

/**
 * Loads stored branding once on mount; refresh checks again on request. Once data has loaded
 * successfully, a failed GET retains the cached settings and raises refreshFailed.
 */
const useBrandingSettings = (): UseBrandingSettings => {
  const [settings, setSettingsState] = React.useState<BrandingSettings>();
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState<BrandingApiError>();
  const [refreshFailed, setRefreshFailed] = React.useState(false);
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
      setRefreshFailed(false);
      setLoaded(true);
      return result;
    } catch (e) {
      if (controller.signal.aborted) {
        return undefined;
      }
      if (hasSettingsRef.current) {
        // When refresh fails, the form still shows the last values.
        setRefreshFailed(true);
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
    setRefreshFailed(false);
    setLoaded(true);
  }, []);

  React.useEffect(() => {
    refresh();
    return () => abortRef.current?.abort();
  }, [refresh]);

  return React.useMemo(
    () => ({
      settings,
      loaded,
      error,
      notAvailable: error?.status === 404,
      refreshFailed,
      refresh,
      setSettings,
    }),
    [settings, loaded, error, refreshFailed, refresh, setSettings],
  );
};

export default useBrandingSettings;
