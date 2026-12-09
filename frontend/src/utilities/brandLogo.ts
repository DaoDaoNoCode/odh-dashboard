import { getBrandLogo } from '@odh-dashboard/ui-core/utilities/branding';
import { ODH_LOGO, ODH_LOGO_DARK } from './const';

/**
 * Masthead and About imagery: the logo of the brand stamped into the page when it has one,
 * otherwise the /images asset from the build.
 */
export const getDashboardLogoSrc = (theme: string | undefined): string => {
  const isDark = theme === 'dark';
  return (
    getBrandLogo(isDark ? 'dark' : 'light') ??
    `${window.location.origin}/images/${isDark ? ODH_LOGO_DARK : ODH_LOGO}`
  );
};
