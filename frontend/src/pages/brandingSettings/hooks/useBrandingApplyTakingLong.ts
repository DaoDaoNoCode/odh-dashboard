import * as React from 'react';
import { BRANDING_APPLY_HINT_MS } from '#~/pages/brandingSettings/const';
import { BrandingSettings } from '#~/pages/brandingSettings/types';

/**
 * True once the stored revision has been Pending or Restarting for longer than the hint delay.
 * Moving from Pending to Restarting keeps the timer; a new revision starts it again.
 */
const useBrandingApplyTakingLong = (
  stored: BrandingSettings,
  delay: number = BRANDING_APPLY_HINT_MS,
): boolean => {
  const { state } = stored.status;
  const isApplying = state === 'Pending' || state === 'Restarting';
  const [longFor, setLongFor] = React.useState<string>();

  React.useEffect(() => {
    if (!isApplying) {
      return undefined;
    }
    const timer = setTimeout(() => setLongFor(stored.resourceVersion), delay);
    return () => clearTimeout(timer);
  }, [isApplying, stored.resourceVersion, delay]);

  return isApplying && longFor === stored.resourceVersion;
};

export default useBrandingApplyTakingLong;
