import './BrandingBacking.scss';

/** Fixed light or dark masthead backing from BrandingBacking.scss, independent of the page theme. */
export const getBrandingBackingClassName = (theme: 'light' | 'dark'): string =>
  `odh-branding-backing${theme === 'dark' ? ' m-dark' : ''}`;
