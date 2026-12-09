import type { PageBranding } from '@odh-dashboard/ui-core/utilities/branding';

export const mockPageBranding = ({
  appName = 'Acme AI',
  aboutText,
  logoLight,
  logoDark,
}: PageBranding = {}): PageBranding => ({
  appName,
  ...(aboutText && { aboutText }),
  ...(logoLight && { logoLight }),
  ...(logoDark && { logoDark }),
});
