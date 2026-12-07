import { act } from 'react';
import { testHook } from '@odh-dashboard/jest-config/hooks';
import { mockBrandingSettings } from '#~/__mocks__/mockBrandingSettings';
import useBrandingApplyTakingLong from '#~/pages/brandingSettings/hooks/useBrandingApplyTakingLong';
import { BrandingStatusState } from '#~/pages/brandingSettings/types';

const settings = (state: BrandingStatusState, resourceVersion = '2') =>
  mockBrandingSettings({ resourceVersion, status: { state, message: '' } });

describe('useBrandingApplyTakingLong', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('turns true once Pending lasts longer than the delay', () => {
    const renderResult = testHook(useBrandingApplyTakingLong)(settings('Pending'), 1000);
    expect(renderResult.result.current).toBe(false);

    act(() => {
      jest.advanceTimersByTime(999);
    });
    expect(renderResult.result.current).toBe(false);

    act(() => {
      jest.advanceTimersByTime(1);
    });
    expect(renderResult.result.current).toBe(true);
  });

  it('keeps the timer from Pending to Restarting', () => {
    const renderResult = testHook(useBrandingApplyTakingLong)(settings('Pending'), 1000);
    act(() => {
      jest.advanceTimersByTime(600);
    });
    renderResult.rerender(settings('Restarting'), 1000);
    act(() => {
      jest.advanceTimersByTime(400);
    });
    expect(renderResult.result.current).toBe(true);
  });

  it('turns false when the brand is applied or a new revision starts', () => {
    const renderResult = testHook(useBrandingApplyTakingLong)(settings('Restarting'), 1000);
    act(() => {
      jest.advanceTimersByTime(1000);
    });
    expect(renderResult.result.current).toBe(true);

    renderResult.rerender(settings('Pending', '3'), 1000);
    expect(renderResult.result.current).toBe(false);

    renderResult.rerender(settings('Applied', '3'), 1000);
    act(() => {
      jest.advanceTimersByTime(5000);
    });
    expect(renderResult.result.current).toBe(false);
  });

  it('stays false for a stored brand that is not being applied', () => {
    const renderResult = testHook(useBrandingApplyTakingLong)(settings('Invalid'), 1000);
    act(() => {
      jest.advanceTimersByTime(5000);
    });
    expect(renderResult.result.current).toBe(false);
  });
});
