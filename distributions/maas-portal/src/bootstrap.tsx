import { createDistribution } from '@odh-dashboard/base-distribution';
import { getBrandLogo } from '@odh-dashboard/ui-core/utilities/branding';
import pluginExtensions, { featureFlags } from './distribution-extensions';
import K8sSdkProvider from './providers/K8sSdkProvider';
import PortalContextProvider from './providers/PortalContextProvider';
import { PORTAL_BASE_PATH, PORTAL_MODELS_PATH } from './portalPaths';

// RHAISTRAT-3163 POC — wire up app.masthead/brand on the portal (details in ./extensions.ts).
// On first import the brand reader snapshots the page; configure the flag in this entry module only.
const PORTAL_BRAND_LOGO_FLAG = 'portalBrandLogo';

createDistribution({
  extensions: pluginExtensions,
  featureFlags: { ...featureFlags, [PORTAL_BRAND_LOGO_FLAG]: !!getBrandLogo('light') },
  AppWrapper: PortalContextProvider,
  PluginStoreWrapper: K8sSdkProvider,
  basename: PORTAL_BASE_PATH,
  // '/maas' also replaces the MaaS package's own /maas redirect route.
  redirects: { '/': PORTAL_MODELS_PATH, '/maas': PORTAL_MODELS_PATH },
});
