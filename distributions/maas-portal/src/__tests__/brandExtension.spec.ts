import { PluginStore } from '@odh-dashboard/plugin-core';
import { isMastheadBrandExtension } from '@odh-dashboard/plugin-core/extension-points';
import localExtensions from '../extensions';

// The brand extension does not depend on a brand being set: PortalBrandLogo shows the logo of the
// brand rendered into the page or the shell's own one.
describe('portal brand extension', () => {
  let warnSpy: jest.SpyInstance;

  beforeEach(() => {
    // A store populated solely from local extensions cannot satisfy patches aimed at package extensions.
    warnSpy = jest.spyOn(console, 'warn').mockImplementation();
  });

  afterEach(() => {
    warnSpy.mockRestore();
  });

  it('is active without any feature flag', () => {
    const store = new PluginStore({ 'maas-portal': localExtensions });
    store.setFeatureFlags({});
    const brands = store.getExtensions().filter(isMastheadBrandExtension);
    expect(brands).toHaveLength(1);
    expect(brands[0].flags).toBeUndefined();
  });
});
