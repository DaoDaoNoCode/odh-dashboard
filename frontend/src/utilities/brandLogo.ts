import { getBrandLogo, type PageBranding } from '@odh-dashboard/ui-core/utilities/branding';
import { ODH_LOGO, ODH_LOGO_DARK } from './const';

/** The dashboard's core-bff brand read API, which open pages ask for a changed brand. */
export const DASHBOARD_BRAND_API_URL = '/core-bff/api/v1/branding/default';

/**
 * Masthead and About imagery: the brand logo when the brand has one, otherwise the /images asset
 * from the build. Pass the live brand (useLiveBranding) so a changed brand shows without a reload.
 */
export const getDashboardLogoSrc = (theme: string | undefined, brand?: PageBranding): string => {
  const isDark = theme === 'dark';
  return (
    getBrandLogo(isDark ? 'dark' : 'light', brand) ??
    `${window.location.origin}/images/${isDark ? ODH_LOGO_DARK : ODH_LOGO}`
  );
};
