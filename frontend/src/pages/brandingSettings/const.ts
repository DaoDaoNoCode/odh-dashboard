import type { AccessReviewResourceAttributes } from '@odh-dashboard/k8s-core';
import { BrandingSlot } from './types';

export const BRANDING_NAME_MAX_LENGTH = 64;
export const BRANDING_ABOUT_MAX_LENGTH = 1000;
export const BRANDING_FILE_MAX_BYTES = 128 * 1024;
export const BRANDING_TOTAL_MAX_BYTES = 800 * 1024;
export const BRANDING_WIDE_LOGO_RATIO = 5;
export const BRANDING_POLL_INTERVAL_MS = 3000;
export const BRANDING_POLL_MAX_INTERVAL_MS = 30000;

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

export const BRANDING_PENDING_MESSAGE =
  'Saved. The dashboard restarts to apply the brand; this takes about a minute.';

/** Who may open the page: the same check the Settings nav entry uses. */
export const BRANDING_ACCESS_REVIEW: AccessReviewResourceAttributes = {
  group: 'services.platform.opendatahub.io',
  resource: 'auths',
  verb: 'patch',
  name: 'auth',
};
