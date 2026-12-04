import type { PageBranding } from '@odh-dashboard/ui-core/utilities/branding';

export const mockPageBranding = ({
  appName = 'Acme AI',
  logoLight,
  logoDark,
}: PageBranding = {}): PageBranding => ({
  appName,
  ...(logoLight && { logoLight }),
  ...(logoDark && { logoDark }),
});
