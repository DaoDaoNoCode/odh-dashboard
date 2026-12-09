import { act } from 'react';
import { testHook } from '@odh-dashboard/jest-config/hooks';
import { mockBrandingSettings } from '#~/__mocks__/mockBrandingSettings';
import { BrandingApiError, getBrandingSettings } from '#~/services/brandingSettingsService';
import useBrandingSettings from '#~/pages/brandingSettings/hooks/useBrandingSettings';

jest.mock('#~/services/brandingSettingsService', () => ({
  ...jest.requireActual('#~/services/brandingSettingsService'),
  getBrandingSettings: jest.fn(),
}));

const mockGet = jest.mocked(getBrandingSettings);

const loading = mockBrandingSettings({ status: { state: 'Loading', message: '' } });
const live = mockBrandingSettings({ status: { state: 'Live', message: '' } });

describe('useBrandingSettings', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('loads the settings', async () => {
    mockGet.mockResolvedValue(live);
    const renderResult = testHook(useBrandingSettings)();
    expect(renderResult.result.current.loaded).toBe(false);

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current).toMatchObject({
      settings: live,
      loaded: true,
      error: undefined,
      notAvailable: false,
    });
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('reports a 404 as not available', async () => {
    mockGet.mockRejectedValue(new BrandingApiError('not found', 404));
    const renderResult = testHook(useBrandingSettings)();

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current.loaded).toBe(true);
    expect(renderResult.result.current.notAvailable).toBe(true);
  });

  it('loads once and does not check again by itself while Loading', async () => {
    jest.useFakeTimers();
    mockGet.mockResolvedValue(loading);
    const renderResult = testHook(useBrandingSettings)();
    await renderResult.waitForNextUpdate();
    expect(renderResult.result.current.settings?.status.state).toBe('Loading');

    await act(async () => {
      jest.advanceTimersByTime(60000);
    });
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('checks again on refresh', async () => {
    mockGet.mockResolvedValueOnce(loading).mockResolvedValueOnce(live);
    const renderResult = testHook(useBrandingSettings)();
    await renderResult.waitForNextUpdate();
    expect(renderResult.result.current.settings).toBe(loading);

    await act(async () => {
      await renderResult.result.current.refresh();
    });
    expect(mockGet).toHaveBeenCalledTimes(2);
    expect(renderResult.result.current.settings).toBe(live);
  });

  it('stores a saved result without another GET', async () => {
    mockGet.mockResolvedValue(live);
    const renderResult = testHook(useBrandingSettings)();
    await renderResult.waitForNextUpdate();

    act(() => renderResult.result.current.setSettings(loading));
    expect(renderResult.result.current.settings).toBe(loading);
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('should report a failed first load as an error', async () => {
    mockGet.mockRejectedValue(new BrandingApiError('unavailable', 503));
    const renderResult = testHook(useBrandingSettings)();

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current).toMatchObject({
      settings: undefined,
      loaded: true,
      notAvailable: false,
      refreshFailed: false,
    });
    expect(renderResult.result.current.error?.status).toBe(503);
  });

  it.each([404, 502, 503])(
    'should keep the settings when a refresh after the first load fails with %s',
    async (status) => {
      mockGet
        .mockResolvedValueOnce(loading)
        .mockRejectedValueOnce(new BrandingApiError('refresh failed', status))
        .mockResolvedValueOnce(live);
      const renderResult = testHook(useBrandingSettings)();
      await renderResult.waitForNextUpdate();

      await act(async () => {
        await renderResult.result.current.refresh();
      });
      expect(mockGet).toHaveBeenCalledTimes(2);
      expect(renderResult.result.current).toMatchObject({
        settings: loading,
        error: undefined,
        notAvailable: false,
        refreshFailed: true,
      });

      await act(async () => {
        await renderResult.result.current.refresh();
      });
      expect(mockGet).toHaveBeenCalledTimes(3);
      expect(renderResult.result.current).toMatchObject({
        settings: live,
        refreshFailed: false,
      });
    },
  );

  it('should clear a failed refresh after a save', async () => {
    mockGet
      .mockResolvedValueOnce(loading)
      .mockRejectedValueOnce(new BrandingApiError('refresh failed', 503));
    const renderResult = testHook(useBrandingSettings)();
    await renderResult.waitForNextUpdate();
    await act(async () => {
      await renderResult.result.current.refresh();
    });
    expect(renderResult.result.current.refreshFailed).toBe(true);

    act(() => renderResult.result.current.setSettings(live));
    expect(renderResult.result.current).toMatchObject({ settings: live, refreshFailed: false });
  });
});
