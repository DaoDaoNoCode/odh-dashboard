import React from 'react';
import { render, screen } from '@testing-library/react';
import { useThemeContext } from '@odh-dashboard/base-distribution';

jest.mock('@odh-dashboard/base-distribution', () => ({
  useThemeContext: jest.fn(),
}));

const mockUseThemeContext = jest.mocked(useThemeContext);

const LIGHT = '/maas-portal/branding/aaaa/logo-light.svg';
const DARK = '/maas-portal/branding/bbbb/logo-dark.svg';

// After the reader module loads, brand state is frozen; every test inserts a branding-json
// script element on the page, then reloads the component import inside isolateModules.
const renderWithPage = (theme: 'light' | 'dark', pageBrand?: Record<string, string>) => {
  document.getElementById('branding-json')?.remove();
  if (pageBrand) {
    const script = document.createElement('script');
    script.id = 'branding-json';
    script.type = 'application/json';
    script.textContent = JSON.stringify(pageBrand);
    document.head.appendChild(script);
  }
  mockUseThemeContext.mockReturnValue({ theme } as ReturnType<typeof useThemeContext>);
  let PortalBrandLogo: React.FC = () => null;
  jest.isolateModules(() => {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    PortalBrandLogo = require('../PortalBrandLogo').default;
  });
  return render(<PortalBrandLogo />);
};

describe('PortalBrandLogo', () => {
  afterEach(() => {
    document.getElementById('branding-json')?.remove();
  });

  it('shows the light brand logo with the brand name as alt text', () => {
    renderWithPage('light', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: DARK });
    const img = screen.getByRole('img');
    expect(img).toHaveAttribute('src', LIGHT);
    expect(img).toHaveAttribute('alt', 'Acme Model Portal');
    expect(img).toHaveStyle({ maxHeight: '36px' });
  });

  it('shows the dark brand logo on the dark theme', () => {
    renderWithPage('dark', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: DARK });
    const img = screen.getByRole('img');
    expect(img).toHaveAttribute('src', DARK);
    expect(img).toHaveAttribute('alt', 'Acme Model Portal');
  });

  it('shows the light logo on the dark theme for a brand with only a light logo', () => {
    // Tenants that only provide a light logo still get core-bff mirroring that URL into logoDark.
    renderWithPage('dark', { appName: 'Acme Model Portal', logoLight: LIGHT, logoDark: LIGHT });
    expect(screen.getByRole('img')).toHaveAttribute('src', LIGHT);
  });

  it('renders nothing for a brand with a name and no logo', () => {
    const { container } = renderWithPage('light', { appName: 'Acme Model Portal' });
    expect(container).toBeEmptyDOMElement();
  });

  it('renders nothing when the page has no brand', () => {
    const { container } = renderWithPage('light');
    expect(container).toBeEmptyDOMElement();
  });

  it('falls back to the portal name as alt text when the brand has a logo and no name', () => {
    renderWithPage('light', { logoLight: LIGHT, logoDark: DARK });
    expect(screen.getByRole('img')).toHaveAttribute('alt', 'MaaS Portal');
  });
});
