import React from 'react';
import { Brand } from '@patternfly/react-core';
import { useThemeContext } from '@odh-dashboard/base-distribution';
import { brandOr, getBrandLogo } from '@odh-dashboard/ui-core/utilities/branding';

/**
 * Portal masthead graphic shown wherever page branding is available (RHAISTRAT-3163 POC).
 *
 * Registered via the `app.masthead/brand` hook in ../extensions.ts and becomes active once
 * bootstrap finds a brand logo in the DOM. Absent a logo, that extension stays unmounted and
 * the shell falls back to its default mark—this component therefore never injects fallback art.
 * Because core-bff persists both light and dark variants, theme switches still pick up a logo.
 */
const PortalBrandLogo: React.FC = () => {
  const { theme } = useThemeContext();
  const logo = getBrandLogo(theme === 'dark' ? 'dark' : 'light');
  if (!logo) {
    return null;
  }
  // Shell paths that render logoComponent ignore the extension logoAlt, so we set alt on Brand ourselves.
  // maxHeight mirrors the shell default 36px; a shell that constrains the brand area further still governs layout.
  return (
    <Brand src={logo} alt={brandOr('MaaS Portal')} style={{ maxHeight: '36px', width: 'auto' }} />
  );
};

export default PortalBrandLogo;
