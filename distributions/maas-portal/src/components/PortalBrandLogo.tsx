import React from 'react';
import { Brand } from '@patternfly/react-core';
import { ShellDefaultLogo, useThemeContext } from '@odh-dashboard/base-distribution';
import {
  brandOr,
  getBrandLogo,
  PAGE_BRANDING,
  type PageBranding,
} from '@odh-dashboard/ui-core/utilities/branding';

/**
 * Portal masthead logo (RHAISTRAT-3163 POC), registered through `app.masthead/brand` in
 * ../extensions.ts.
 *
 * It shows the brand stamped into the page; a changed brand shows after a reload. Without a brand
 * logo it shows the shell's own logo. core-bff fills logoDark with the light logo when no dark one
 * is set, so the dark theme always has a brand logo when the light one exists.
 */
const PortalBrandLogo: React.FC<{ brand?: PageBranding }> = ({ brand = PAGE_BRANDING }) => {
  const { theme } = useThemeContext();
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
