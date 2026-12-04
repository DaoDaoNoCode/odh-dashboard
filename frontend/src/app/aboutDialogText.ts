import {
  PAGE_BRANDING,
  PRODUCT_IDENTITY_NAME,
  type PageBranding,
} from '@odh-dashboard/ui-core/utilities/branding';

/**
 * On branded pages, enabling this keeps a constant "Based on <product>" row in About and leaves the
 * release name in the version value. Disabled, branded About skips attribution and shows only the
 * raw version number.
 */
export const SHOW_RED_HAT_ATTRIBUTION_WHEN_BRANDED = true;

// eslint-disable-next-line no-restricted-syntax -- Installed-product About blurb; used when the page has no brand
const RHOAI_ABOUT_TEXT = `Red Hat® OpenShift® AI (formerly Red Hat OpenShift Data Science) is a flexible, scalable MLOps platform for data scientists and developers of artificial intelligence and machine learning (AI/ML) applications. Built using open source technologies, OpenShift AI supports the full lifecycle of AI/ML experiments and models, on premise and in the public cloud.`;
// eslint-disable-next-line no-restricted-syntax -- Installed-product About blurb; used when the page has no brand
const ODH_ABOUT_TEXT = `Open Data Hub is an open source AI platform designed for the hybrid cloud. The community seeks to bridge the gap between application developers, data stewards, and data scientists by blending the leading open source AI tools with a unifying and intuitive user experience. Open Data Hub supports the full lifecycle of AI/ML experiments and models.`;
// eslint-disable-next-line no-restricted-syntax -- Default release label if the cluster omits one
const RHOAI_DEFAULT_RELEASE_NAME = 'OpenShift AI';
// eslint-disable-next-line no-restricted-syntax -- Default release label if the cluster omits one
const ODH_DEFAULT_RELEASE_NAME = 'Open Data Hub';

export type AboutDialogText = {
  /**
   * Paragraph under the About heading: the installed product's copy when unbranded, the admin's
   * brand aboutText when branded (omitted when the brand has none). Plain text; may hold newlines.
   */
  aboutText?: string;
  /** Static "based on" line for white-label installs that reference the upstream product. */
  attribution?: string;
  /** Displayed in the Product version row. */
  version: string;
};

type AboutDialogTextOptions = {
  isRHOAI: boolean;
  release?: { name?: string; version?: string };
  brand?: PageBranding;
  showRedHatAttribution?: boolean;
  productIdentityName?: string;
};

/** Builds About dialog copy: description paragraph, optional attribution, and version string. */
export const getAboutDialogText = ({
  isRHOAI,
  release,
  brand = PAGE_BRANDING,
  showRedHatAttribution = SHOW_RED_HAT_ATTRIBUTION_WHEN_BRANDED,
  productIdentityName = PRODUCT_IDENTITY_NAME,
}: AboutDialogTextOptions): AboutDialogText => {
  const releaseName =
    release?.name || (isRHOAI ? RHOAI_DEFAULT_RELEASE_NAME : ODH_DEFAULT_RELEASE_NAME);
  const versionWithName = release?.version ? `${releaseName} ${release.version}` : 'Unknown';

  if (!brand?.appName) {
    return { aboutText: isRHOAI ? RHOAI_ABOUT_TEXT : ODH_ABOUT_TEXT, version: versionWithName };
  }
  const brandAboutText = brand.aboutText?.trim() ? { aboutText: brand.aboutText } : {};
  if (showRedHatAttribution && productIdentityName) {
    return {
      ...brandAboutText,
      attribution: `Based on ${productIdentityName}`,
      version: versionWithName,
    };
  }
  return { ...brandAboutText, version: release?.version || 'Unknown' };
};
