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

const loading = mockBrandingSettings({ status: { state: 'Loading', message: '' } });
const live = mockBrandingSettings({ status: { state: 'Live', message: '' } });
const invalid = mockBrandingSettings({
  status: { state: 'Invalid', message: 'productName: must not be empty' },
});

describe('useBrandingSettings', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('loads the settings', async () => {
    mockGet.mockResolvedValue(live);
    const renderResult = testHook(useBrandingSettings)(1000);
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
    const renderResult = testHook(useBrandingSettings)(1000);

    await renderResult.waitForNextUpdate();

    expect(renderResult.result.current.loaded).toBe(true);
    expect(renderResult.result.current.notAvailable).toBe(true);
  });

  it('polls while Loading and stops when Live', async () => {
    jest.useFakeTimers();
    mockGet
      .mockResolvedValueOnce(loading)
      // Each GET answers with a new object, as the API does.
      .mockResolvedValueOnce({ ...loading })
      .mockResolvedValueOnce(live);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();
    expect(renderResult.result.current.settings?.status.state).toBe('Loading');

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(renderResult.result.current.settings?.status.state).toBe('Loading');

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });

    expect(renderResult.result.current.settings?.status.state).toBe('Live');
    expect(mockGet).toHaveBeenCalledTimes(3);

    await act(async () => {
      jest.advanceTimersByTime(5000);
    });
    expect(mockGet).toHaveBeenCalledTimes(3);
  });

  it.each(['None', 'Live', 'Invalid'] as const)(
    'does not poll when the state is %s',
    async (state) => {
      jest.useFakeTimers();
      mockGet.mockResolvedValue(
        state === 'Invalid' ? invalid : mockBrandingSettings({ status: { state, message: '' } }),
      );
      const renderResult = testHook(useBrandingSettings)(1000);
      await renderResult.waitForNextUpdate();
      await act(async () => {
        jest.advanceTimersByTime(5000);
      });
      expect(mockGet).toHaveBeenCalledTimes(1);
    },
  );

  it('stops polling on unmount', async () => {
    jest.useFakeTimers();
    mockGet.mockResolvedValue(loading);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();

    renderResult.unmount();
    jest.advanceTimersByTime(5000);

    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('stores a saved result and starts polling it', async () => {
    jest.useFakeTimers();
    mockGet.mockResolvedValueOnce(live).mockResolvedValueOnce(live);
    const renderResult = testHook(useBrandingSettings)(1000);
    await renderResult.waitForNextUpdate();

    act(() => renderResult.result.current.setSettings(loading));
    expect(renderResult.result.current.settings).toBe(loading);

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(mockGet).toHaveBeenCalledTimes(2);
    expect(renderResult.result.current.settings).toBe(live);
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
        .mockResolvedValueOnce(loading)
        .mockRejectedValueOnce(new BrandingApiError('poll failed', status))
        .mockResolvedValueOnce(live);
      const renderResult = testHook(useBrandingSettings)(1000);
      await renderResult.waitForNextUpdate();

      await act(async () => {
        jest.advanceTimersByTime(1000);
      });
      expect(mockGet).toHaveBeenCalledTimes(2);
      expect(renderResult.result.current).toMatchObject({
        settings: loading,
        error: undefined,
        notAvailable: false,
        refreshFailed: true,
      });

      await act(async () => {
        jest.advanceTimersByTime(1000);
      });
      expect(mockGet).toHaveBeenCalledTimes(3);
      expect(renderResult.result.current).toMatchObject({
        settings: live,
        refreshFailed: false,
      });
    },
  );

  it('should back off while polls keep failing', async () => {
    jest.useFakeTimers();
    mockGet
      .mockResolvedValueOnce(loading)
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
    expect(renderResult.result.current.settings).toBe(loading);
  });

  it('should stop polling after the attempt bound while the status stays Loading, and check again on retry', async () => {
    jest.useFakeTimers();
    mockGet.mockImplementation(() => Promise.resolve({ ...loading }));
    const renderResult = testHook(useBrandingSettings)(1000, 3);
    await renderResult.waitForNextUpdate();
    expect(renderResult.result.current.checkStopped).toBe(false);

    for (let i = 0; i < 2; i++) {
      // eslint-disable-next-line no-await-in-loop
      await act(async () => {
        jest.advanceTimersByTime(1000);
      });
    }
    expect(mockGet).toHaveBeenCalledTimes(3);
    expect(renderResult.result.current.checkStopped).toBe(true);

    await act(async () => {
      jest.advanceTimersByTime(10000);
    });
    expect(mockGet).toHaveBeenCalledTimes(3);

    mockGet.mockResolvedValue(live);
    await act(async () => {
      renderResult.result.current.retryCheck();
    });
    expect(mockGet).toHaveBeenCalledTimes(4);
    expect(renderResult.result.current).toMatchObject({ checkStopped: false, settings: live });
  });

  it('should stop polling after the attempt bound while polls keep failing', async () => {
    jest.useFakeTimers();
    mockGet
      .mockResolvedValueOnce(loading)
      .mockRejectedValue(new BrandingApiError('poll failed', 503));
    const renderResult = testHook(useBrandingSettings)(1000, 3);
    await renderResult.waitForNextUpdate();

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(mockGet).toHaveBeenCalledTimes(3);
    expect(renderResult.result.current).toMatchObject({
      checkStopped: true,
      refreshFailed: false,
      settings: loading,
    });

    await act(async () => {
      jest.advanceTimersByTime(60000);
    });
    expect(mockGet).toHaveBeenCalledTimes(3);
  });

  it('should start counting again after a save', async () => {
    jest.useFakeTimers();
    mockGet.mockImplementation(() => Promise.resolve({ ...loading }));
    const renderResult = testHook(useBrandingSettings)(1000, 2);
    await renderResult.waitForNextUpdate();
    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(renderResult.result.current.checkStopped).toBe(true);

    act(() => renderResult.result.current.setSettings({ ...loading }));
    expect(renderResult.result.current.checkStopped).toBe(false);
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
