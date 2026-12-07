import { act } from 'react';
import { testHook } from '@odh-dashboard/jest-config/hooks';
import { mockBrandingSettings } from '#~/__mocks__/mockBrandingSettings';
import { BrandingApiError, getBrandingSettings } from '#~/services/brandingSettingsService';
import useBrandingSettings, {
  getBrandingPollDelay,
} from '#~/pages/brandingSettings/hooks/useBrandingSettings';

jest.mock('#~/services/brandingSettingsService', () => ({
  ...jest.requireActual('#~/services/brandingSettingsService'),
  getBrandingSettings: jest.fn(),
}));

const mockGet = jest.mocked(getBrandingSettings);

const pending = mockBrandingSettings({ status: { state: 'Pending', message: '' } });
const restarting = mockBrandingSettings({ status: { state: 'Restarting', message: '' } });
const applied = mockBrandingSettings({ status: { state: 'Applied', message: '' } });

describe('useBrandingSettings', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('loads the settings', async () => {
    mockGet.mockResolvedValue(applied);
    const renderResult = testHook(useBrandingSettings)(1000);
    expect(renderResult.result.current.loaded).toBe(false);

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current).toMatchObject({
      settings: applied,
      loaded: true,
      error: undefined,
      notAvailable: false,
    });
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('reports a 404 as not available', async () => {
    mockGet.mockRejectedValue(new BrandingApiError('not found', 404));
    const renderResult = testHook(useBrandingSettings)(1000);

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current.loaded).toBe(true);
    expect(renderResult.result.current.notAvailable).toBe(true);
  });

  it('polls while Pending and Restarting and stops when Applied', async () => {
    jest.useFakeTimers();
    mockGet
      .mockResolvedValueOnce(pending)
      .mockResolvedValueOnce(restarting)
      .mockResolvedValueOnce(applied);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();
    expect(renderResult.result.current.settings?.status.state).toBe('Pending');

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(renderResult.result.current.settings?.status.state).toBe('Restarting');

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });

    expect(renderResult.result.current.settings?.status.state).toBe('Applied');
    expect(mockGet).toHaveBeenCalledTimes(3);

    await act(async () => {
      jest.advanceTimersByTime(5000);
    });
    expect(mockGet).toHaveBeenCalledTimes(3);
  });

  it('stops polling on unmount', async () => {
    jest.useFakeTimers();
    mockGet.mockResolvedValue(pending);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();

    renderResult.unmount();
    jest.advanceTimersByTime(5000);

    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('stores a saved result and starts polling it', async () => {
    jest.useFakeTimers();
    mockGet.mockResolvedValueOnce(applied).mockResolvedValueOnce(applied);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();

    act(() => renderResult.result.current.setSettings(pending));
    expect(renderResult.result.current.settings).toBe(pending);

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(mockGet).toHaveBeenCalledTimes(2);
    expect(renderResult.result.current.settings).toBe(applied);
  });

  it('should report a failed first load as an error', async () => {
    mockGet.mockRejectedValue(new BrandingApiError('unavailable', 503));
    const renderResult = testHook(useBrandingSettings)(1000);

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
    'should keep the settings and retry when a poll after the first load fails with %s',
    async (status) => {
      jest.useFakeTimers();
      mockGet
        .mockResolvedValueOnce(pending)
        .mockRejectedValueOnce(new BrandingApiError('poll failed', status))
        .mockResolvedValueOnce(applied);
      const renderResult = testHook(useBrandingSettings)(1000);
      await renderResult.waitForNextUpdate();

      await act(async () => {
        jest.advanceTimersByTime(1000);
      });
      expect(mockGet).toHaveBeenCalledTimes(2);
      expect(renderResult.result.current).toMatchObject({
        settings: pending,
        error: undefined,
        notAvailable: false,
        refreshFailed: true,
      });

      await act(async () => {
        jest.advanceTimersByTime(1000);
      });
      expect(mockGet).toHaveBeenCalledTimes(3);
      expect(renderResult.result.current).toMatchObject({
        settings: applied,
        refreshFailed: false,
      });
    },
  );

  it('should back off while polls keep failing', async () => {
    jest.useFakeTimers();
    mockGet
      .mockResolvedValueOnce(pending)
      .mockRejectedValue(new BrandingApiError('poll failed', 503));
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();

    // Failures 1, 2, 3 are each followed by a longer wait: 1 s, 2 s, then 4 s.
    for (const [wait, calls] of [
      [1000, 2],
      [1000, 3],
      [1999, 3],
      [1, 4],
      [3999, 4],
      [1, 5],
    ]) {
      // eslint-disable-next-line no-await-in-loop
      await act(async () => {
        jest.advanceTimersByTime(wait);
      });
      expect(mockGet).toHaveBeenCalledTimes(calls);
    }
    expect(renderResult.result.current.refreshFailed).toBe(true);
    expect(renderResult.result.current.settings).toBe(pending);
  });
});

describe('getBrandingPollDelay', () => {
  it('should use the poll interval before and after the first failure', () => {
    expect(getBrandingPollDelay(0, 3000)).toBe(3000);
    expect(getBrandingPollDelay(1, 3000)).toBe(3000);
  });

  it('should double the delay for each failure up to the cap', () => {
    expect(getBrandingPollDelay(2, 3000)).toBe(6000);
    expect(getBrandingPollDelay(3, 3000)).toBe(12000);
    expect(getBrandingPollDelay(4, 3000)).toBe(24000);
    expect(getBrandingPollDelay(5, 3000)).toBe(30000);
    expect(getBrandingPollDelay(10, 3000)).toBe(30000);
  });
});
