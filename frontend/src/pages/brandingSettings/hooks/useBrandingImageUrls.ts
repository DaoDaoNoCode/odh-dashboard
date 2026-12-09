import * as React from 'react';
import { getBrandingFileUrl } from '#~/services/brandingSettingsService';
import { BRANDING_SLOTS } from '#~/pages/brandingSettings/const';
import { BrandingSettings, BrandingSlot } from '#~/pages/brandingSettings/types';

export type BrandingImageUrls = Partial<Record<BrandingSlot, string>>;

/**
 * Derives per-slot preview URLs matching what would apply after a save—blob URLs for in-progress
 * uploads, the files endpoint when server-backed assets remain and the slot is not removed, and no
 * URL when a slot is empty or slated for deletion. Blob URLs are released whenever the file map
 * changes and again on hook teardown.
 */
const useBrandingImageUrls = (
  files: Partial<Record<BrandingSlot, File>>,
  removed: BrandingSlot[],
  stored: BrandingSettings | undefined,
): BrandingImageUrls => {
  const [blobUrls, setBlobUrls] = React.useState<BrandingImageUrls>({});

  React.useEffect(() => {
    const urls: BrandingImageUrls = {};
    BRANDING_SLOTS.forEach((slot) => {
      const file = files[slot];
      if (file) {
        urls[slot] = URL.createObjectURL(file);
      }
    });
    setBlobUrls(urls);
    return () => {
      Object.values(urls).forEach((url) => URL.revokeObjectURL(url));
    };
  }, [files]);

  return React.useMemo(() => {
    const urls: BrandingImageUrls = {};
    BRANDING_SLOTS.forEach((slot) => {
      const storedFile = stored?.files[slot];
      if (files[slot]) {
        urls[slot] = blobUrls[slot];
      } else if (storedFile && !removed.includes(slot)) {
        urls[slot] = getBrandingFileUrl(slot, storedFile.sha256);
      }
    });
    return urls;
  }, [blobUrls, files, removed, stored]);
};

export default useBrandingImageUrls;
