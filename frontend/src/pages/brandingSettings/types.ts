export type BrandingSlot =
  | 'logoLight'
  | 'logoDark'
  | 'favicon'
  | 'portalLogoLight'
  | 'portalLogoDark'
  | 'portalFavicon';

export type BrandingFile = {
  key: string;
  contentType: 'image/svg+xml' | 'image/png' | 'image/x-icon';
  size: number;
  sha256: string;
};

export type BrandingStatusState = 'None' | 'Pending' | 'Restarting' | 'Applied' | 'Invalid';

export type BrandingStatus = {
  state: BrandingStatusState;
  message: string;
};

export type BrandingSettings = {
  productName: string;
  portalName: string;
  aboutText: string;
  files: Partial<Record<BrandingSlot, BrandingFile>>;
  resourceVersion: string;
  changedBy: string;
  changedAt: string;
  managedExternally: boolean;
  status: BrandingStatus;
};

/** What the branding form holds while editing; files and removed list deltas from persisted branding only. */
export type BrandingFormValues = {
  productName: string;
  portalName: string;
  aboutText: string;
  /** File uploads selected for each slot during this edit. */
  files: Partial<Record<BrandingSlot, File>>;
  /** Slots whose saved assets the user cleared. */
  removed: BrandingSlot[];
};

export type BrandingFormErrors = Partial<
  Record<'productName' | 'portalName' | 'aboutText' | 'total' | BrandingSlot, string>
>;
