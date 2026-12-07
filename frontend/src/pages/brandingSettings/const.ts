import type { AccessReviewResourceAttributes } from '@odh-dashboard/k8s-core';
import { BrandingSlot } from './types';

export const BRANDING_NAME_MAX_LENGTH = 64;
export const BRANDING_ABOUT_MAX_LENGTH = 1000;
export const BRANDING_FILE_MAX_BYTES = 128 * 1024;
export const BRANDING_TOTAL_MAX_BYTES = 800 * 1024;
/** About 8:1: the masthead logo box is about 189 x 36 px, so a wider logo shows under about 24 px high. */
export const BRANDING_WIDE_LOGO_RATIO = 8;
export const BRANDING_POLL_INTERVAL_MS = 3000;
export const BRANDING_POLL_MAX_INTERVAL_MS = 30000;
/** How long Pending and Restarting may last before the page hints that something is wrong. */
export const BRANDING_APPLY_HINT_MS = 3 * 60 * 1000;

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

export const BRANDING_PENDING_MESSAGE = 'Saved. The dashboard operator is picking up the brand.';
export const BRANDING_RESET_MESSAGE =
  'The default brand returns after the dashboard restarts, about a minute.';
export const BRANDING_SLOW_APPLY_MESSAGE =
  'This is taking longer than expected. Check the dashboard operator.';
export const BRANDING_APPLY_FAILED_MESSAGE =
  'Saved, but the dashboard operator could not apply the brand yet. It retries on its own.';
export const BRANDING_RESTARTING_MESSAGE =
  'Saved. The dashboard is restarting to show the new brand.';

/** Who may open the page: the same check the Settings nav entry uses. */
export const BRANDING_ACCESS_REVIEW: AccessReviewResourceAttributes = {
  group: 'services.platform.opendatahub.io',
  resource: 'auths',
  verb: 'patch',
  name: 'auth',
};
