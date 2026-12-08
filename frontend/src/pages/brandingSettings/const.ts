import type { AccessReviewResourceAttributes } from '@odh-dashboard/k8s-core';
import { BrandingSlot } from './types';

export const BRANDING_NAME_MAX_LENGTH = 64;
export const BRANDING_ABOUT_MAX_LENGTH = 1000;
export const BRANDING_FILE_MAX_BYTES = 128 * 1024;
/**
 * Internal guard, matching core-bff. Files over BRANDING_FILE_MAX_BYTES are left out of the total
 * (they have their own error), and six files of 128 KiB come to 768 KiB, so the form never shows it.
 */
export const BRANDING_TOTAL_MAX_BYTES = 800 * 1024;
/** About 8:1: the masthead logo box is about 189 x 36 px, so a wider logo shows under about 24 px high. */
export const BRANDING_WIDE_LOGO_RATIO = 8;
export const BRANDING_POLL_INTERVAL_MS = 3000;
export const BRANDING_POLL_MAX_INTERVAL_MS = 30000;
/**
 * Polls in a row that may end without a settled status (still Loading, or the GET failed) before
 * the page stops and offers to check again.
 */
export const BRANDING_POLL_MAX_ATTEMPTS = 10;

export const BRANDING_SLOTS: BrandingSlot[] = [
  'logoLight',
  'logoDark',
  'favicon',
  'portalLogoLight',
  'portalLogoDark',
  'portalFavicon',
];

type SlotInfo = {
  label: string;
  extensions: string[];
  /** When this slot has a file, the companion slot given here must have one too. */
  requires?: BrandingSlot;
  isLogo: boolean;
};

export const BRANDING_SLOT_INFO: Record<BrandingSlot, SlotInfo> = {
  logoLight: { label: 'Light logo', extensions: ['svg', 'png'], isLogo: true },
  logoDark: {
    label: 'Dark logo',
    extensions: ['svg', 'png'],
    requires: 'logoLight',
    isLogo: true,
  },
  favicon: { label: 'Tab icon', extensions: ['svg', 'png', 'ico'], isLogo: false },
  portalLogoLight: { label: 'Portal light logo', extensions: ['svg', 'png'], isLogo: true },
  portalLogoDark: {
    label: 'Portal dark logo',
    extensions: ['svg', 'png'],
    requires: 'portalLogoLight',
    isLogo: true,
  },
  portalFavicon: { label: 'Portal tab icon', extensions: ['svg', 'png', 'ico'], isLogo: false },
};

/**
 * Dark logo slots and the light logo dark theme shows when they are empty: core-bff copies the
 * light logo into the dark one when it loads the brand, for the dashboard and the portal alike.
 */
export const BRANDING_DARK_LOGO_FALLBACK: Partial<Record<BrandingSlot, BrandingSlot>> = {
  logoDark: 'logoLight',
  portalLogoDark: 'portalLogoLight',
};

// The status comes from the core-bff that answered: it knows what it serves, not what other
// dashboard pods or the MaaS portal serve.
export const BRANDING_LIVE_MESSAGE = 'This dashboard serves the stored brand.';
export const BRANDING_LIVE_DETAIL =
  'Other dashboard pods and the MaaS portal, where installed, load it within about 5 seconds. Pages that are already open update by themselves within about 30 seconds.';
export const BRANDING_LOADING_MESSAGE = 'This dashboard has not loaded the stored brand yet.';
export const BRANDING_LOADING_DETAIL = 'It checks for changes about every 5 seconds.';
export const BRANDING_INVALID_MESSAGE =
  'The stored brand is not valid. This dashboard keeps serving the brand it served before.';
export const BRANDING_STORED_MESSAGE = 'The stored brand is valid.';
export const BRANDING_STORED_DETAIL =
  'This server does not serve a dashboard page, so it cannot say whether the brand is shown.';
export const BRANDING_CHECK_STOPPED_MESSAGE =
  'Could not check whether this dashboard serves the stored brand.';
export const BRANDING_CHECK_STOPPED_DETAIL = 'The page stopped checking after several tries.';
export const BRANDING_RESET_MESSAGE =
  'This dashboard is back to the default brand. Other dashboard pods and the MaaS portal, where installed, switch within about 5 seconds. Pages that are already open update by themselves within about 30 seconds.';
export const BRANDING_INVALID_HINT =
  'The stored brand settings are not valid. Save a brand, or use Reset to default branding.';

/** Who may open the page: the same check the Settings nav entry uses. */
export const BRANDING_ACCESS_REVIEW: AccessReviewResourceAttributes = {
  group: 'services.platform.opendatahub.io',
  resource: 'auths',
  verb: 'patch',
  name: 'auth',
};
