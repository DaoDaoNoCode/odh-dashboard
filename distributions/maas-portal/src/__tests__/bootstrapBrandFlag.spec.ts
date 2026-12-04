import { createDistribution } from '@odh-dashboard/base-distribution';
import { PluginStore } from '@odh-dashboard/plugin-core';
import { isMastheadBrandExtension } from '@odh-dashboard/plugin-core/extension-points';
import localExtensions from '../extensions';

jest.mock('@odh-dashboard/base-distribution', () => ({ createDistribution: jest.fn() }));
jest.mock(
  '../distribution-extensions',
  () => ({ __esModule: true, default: {}, featureFlags: {} }),
  {
    virtual: true,
  },
);
jest.mock('../providers/K8sSdkProvider', () => ({ __esModule: true, default: () => null }));
jest.mock('../providers/PortalContextProvider', () => ({ __esModule: true, default: () => null }));

const mockCreateDistribution = jest.mocked(createDistribution);

// Run bootstrap for pages with full branding and for those without logos, then capture the feature flags handed to createDistribution.
const bootstrapFlags = (pageBrand?: Record<string, string>): Record<string, boolean> => {
  document.getElementById('branding-json')?.remove();
  if (pageBrand) {
    const script = document.createElement('script');
    script.id = 'branding-json';
    script.type = 'application/json';
    script.textContent = JSON.stringify(pageBrand);
    document.head.appendChild(script);
  }
  mockCreateDistribution.mockClear();
  jest.isolateModules(() => {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    require('../bootstrap');
  });
  return mockCreateDistribution.mock.calls[0][0].featureFlags ?? {};
};

const activeBrandExtensions = (flags: Record<string, boolean>) => {
  const store = new PluginStore({ 'maas-portal': localExtensions });
  store.setFeatureFlags(flags);
  return store.getExtensions().filter(isMastheadBrandExtension);
};

describe('portal brand extension gate', () => {
  let warnSpy: jest.SpyInstance;

  beforeEach(() => {
    // A store populated solely from local extensions cannot satisfy patches aimed at package extensions.
    warnSpy = jest.spyOn(console, 'warn').mockImplementation();
  });

  afterEach(() => {
    warnSpy.mockRestore();
    document.getElementById('branding-json')?.remove();
  });

  it('turns the brand extension on when the page has a brand logo', () => {
    const flags = bootstrapFlags({ appName: 'Acme', logoLight: '/l.svg', logoDark: '/l.svg' });
    expect(flags.portalBrandLogo).toBe(true);
    expect(activeBrandExtensions(flags)).toHaveLength(1);
  });

  it('leaves the brand extension off for a brand with a name and no logo', () => {
    const flags = bootstrapFlags({ appName: 'Acme' });
    expect(flags.portalBrandLogo).toBe(false);
    expect(activeBrandExtensions(flags)).toHaveLength(0);
  });

  it('leaves the brand extension off when the page has no brand', () => {
    const flags = bootstrapFlags();
    expect(flags.portalBrandLogo).toBe(false);
    expect(activeBrandExtensions(flags)).toHaveLength(0);
  });
});
