import React from 'react';
import { act, render, screen } from '@testing-library/react';
import { useThemeContext } from '@odh-dashboard/base-distribution';
import type { PageBranding } from '@odh-dashboard/ui-core/utilities/branding';
import { useLiveBranding } from '@odh-dashboard/ui-core/utilities/liveBranding';
import PortalBrandLogo from '../PortalBrandLogo';

jest.mock('@odh-dashboard/base-distribution', () => ({
  useThemeContext: jest.fn(),
  ShellDefaultLogo: () => <img alt="Red Hat AI (placeholder)" src="data:shell-logo" />,
}));
jest.mock('@odh-dashboard/ui-core/utilities/liveBranding', () => ({
  useLiveBranding: jest.fn(),
}));

const mockUseThemeContext = jest.mocked(useThemeContext);
const mockUseLiveBranding = jest.mocked(useLiveBranding);

const LIGHT = '/maas-portal/branding/default/logo-light.svg?v=aaaa';
const DARK = '/maas-portal/branding/default/logo-dark.svg?v=bbbb';

const renderWith = (theme: 'light' | 'dark', brand?: PageBranding) => {
  mockUseThemeContext.mockReturnValue({ theme } as ReturnType<typeof useThemeContext>);
  mockUseLiveBranding.mockReturnValue(brand ?? {});
  return render(<PortalBrandLogo />);
};

describe('PortalBrandLogo', () => {
  it('shows the light brand logo with the brand name as alt text', () => {
    renderWith('light', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: DARK });
    const img = screen.getByRole('img');
    expect(img).toHaveAttribute('src', LIGHT);
    expect(img).toHaveAttribute('alt', 'Acme Model Portal');
    expect(img).toHaveStyle({ maxHeight: '36px' });
  });

  it('shows the dark brand logo on the dark theme', () => {
    renderWith('dark', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: DARK });
    expect(screen.getByRole('img')).toHaveAttribute('src', DARK);
  });

  it('shows the light logo on the dark theme for a brand with only a light logo', () => {
    // core-bff mirrors the light logo into logoDark when no dark logo is set.
    renderWith('dark', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: LIGHT });
    expect(screen.getByRole('img')).toHaveAttribute('src', LIGHT);
  });

  it("shows the shell's own logo for a brand with a name and no logo", () => {
    renderWith('light', { appName: 'Acme Model Portal' });
    expect(screen.getByRole('img')).toHaveAttribute('src', 'data:shell-logo');
  });

  it("shows the shell's own logo when there is no brand", () => {
    renderWith('light');
    expect(screen.getByRole('img')).toHaveAttribute('src', 'data:shell-logo');
  });

  it('falls back to the portal name as alt text when the brand has a logo and no name', () => {
    renderWith('light', { logoLight: LIGHT, logoDark: DARK });
    expect(screen.getByRole('img')).toHaveAttribute('alt', 'MaaS Portal');
  });

  it('follows the live brand without a remount', () => {
    const { rerender } = renderWith('light');
    expect(screen.getByRole('img')).toHaveAttribute('src', 'data:shell-logo');
    mockUseLiveBranding.mockReturnValue({ appName: 'Acme', logoLight: LIGHT, logoDark: DARK });
    act(() => rerender(<PortalBrandLogo />));
    expect(screen.getByRole('img')).toHaveAttribute('src', LIGHT);
    mockUseLiveBranding.mockReturnValue({});
    act(() => rerender(<PortalBrandLogo />));
    expect(screen.getByRole('img')).toHaveAttribute('src', 'data:shell-logo');
  });
});
