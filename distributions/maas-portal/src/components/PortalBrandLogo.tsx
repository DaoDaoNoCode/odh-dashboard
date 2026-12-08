import React from 'react';
import { Brand } from '@patternfly/react-core';
import { ShellDefaultLogo, useThemeContext } from '@odh-dashboard/base-distribution';
import { brandOr, getBrandLogo } from '@odh-dashboard/ui-core/utilities/branding';
import { useLiveBranding } from '@odh-dashboard/ui-core/utilities/liveBranding';

/**
 * Portal masthead logo (RHAISTRAT-3163 POC), registered through `app.masthead/brand` in
 * ../extensions.ts.
 *
 * It follows the live brand: the one stamped into the page, then whatever the periodic check finds,
 * so a logo added, changed or removed by an admin shows without a reload. Without a brand logo it
 * shows the shell's own logo. core-bff fills logoDark with the light logo when no dark one is set,
 * so the dark theme always has a brand logo when the light one exists.
 */
const PortalBrandLogo: React.FC = () => {
  const { theme } = useThemeContext();
  const brand = useLiveBranding();
  const logo = getBrandLogo(theme === 'dark' ? 'dark' : 'light', brand);
  if (!logo) {
    return <ShellDefaultLogo />;
  }
  // Shell paths that render logoComponent ignore the extension logoAlt, so we set alt on Brand ourselves.
  // maxHeight mirrors the shell default 36px; a shell that constrains the brand area further still governs layout.
  return (
    <Brand
      src={logo}
      alt={brandOr('MaaS Portal', brand)}
      style={{ maxHeight: '36px', width: 'auto' }}
    />
  );
};

export default PortalBrandLogo;
