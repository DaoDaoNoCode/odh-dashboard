import {
  BRANDING_ABOUT_MAX_LENGTH,
  BRANDING_FILE_MAX_BYTES,
  BRANDING_NAME_MAX_LENGTH,
  BRANDING_SLOT_INFO,
  BRANDING_SLOTS,
  BRANDING_TOTAL_MAX_BYTES,
  BRANDING_WIDE_LOGO_RATIO,
} from './const';
import { BrandingFormErrors, BrandingFormValues, BrandingSettings, BrandingSlot } from './types';

const isControlChar = (code: number): boolean => code < 0x20 || code === 0x7f;

/** Tallies length in Unicode code points so limits align with backend counting. */
const charCount = (value: string): number => Array.from(value).length;

export const validateBrandingName = (
  label: string,
  value: string,
  required: boolean,
): string | undefined => {
  const trimmed = value.trim();
  if (!trimmed) {
    return required ? `${label} is required.` : undefined;
  }
  if (charCount(trimmed) > BRANDING_NAME_MAX_LENGTH) {
    return `${label} must be ${BRANDING_NAME_MAX_LENGTH} characters or fewer.`;
  }
  if (trimmed.includes('<') || trimmed.includes('>')) {
    return `${label} cannot contain < or >.`;
  }
  if (Array.from(trimmed).some((c) => isControlChar(c.charCodeAt(0)))) {
    return `${label} cannot contain control characters.`;
  }
  return undefined;
};

/** Persisted about text normalizes CRLF to LF; validation uses that form. */
export const normalizeAboutText = (value: string): string => value.replace(/\r\n/g, '\n');

export const getAboutTextLength = (value: string): number => charCount(normalizeAboutText(value));

export const validateAboutText = (value: string): string | undefined => {
  const normalized = normalizeAboutText(value);
  if (charCount(normalized) > BRANDING_ABOUT_MAX_LENGTH) {
    return `About text must be ${BRANDING_ABOUT_MAX_LENGTH} characters or fewer.`;
  }
  if (
    Array.from(normalized).some((c) => {
      const code = c.charCodeAt(0);
      return isControlChar(code) && c !== '\n' && c !== '\t';
    })
  ) {
    return 'About text cannot contain control characters other than new lines and tabs.';
  }
  return undefined;
};

export const getFileExtension = (fileName: string): string => {
  const dot = fileName.lastIndexOf('.');
  return dot < 0 ? '' : fileName.slice(dot + 1).toLowerCase();
};

export const validateBrandingFile = (slot: BrandingSlot, file: File): string | undefined => {
  const { label, extensions } = BRANDING_SLOT_INFO[slot];
  if (!extensions.includes(getFileExtension(file.name))) {
    return `${label} must be a ${extensions.map((e) => `.${e}`).join(', ')} file.`;
  }
  if (file.size > BRANDING_FILE_MAX_BYTES) {
    return `${label} must be ${BRANDING_FILE_MAX_BYTES / 1024} KiB or smaller.`;
  }
  return undefined;
};

/** Byte length each slot will have once saved, or undefined if the slot has no file. */
export const getEffectiveFileSize = (
  slot: BrandingSlot,
  values: BrandingFormValues,
  stored?: BrandingSettings,
): number | undefined => {
  const newFile = values.files[slot];
  if (newFile) {
    return newFile.size;
  }
  if (values.removed.includes(slot)) {
    return undefined;
  }
  return stored?.files[slot]?.size;
};

export const hasEffectiveFile = (
  slot: BrandingSlot,
  values: BrandingFormValues,
  stored?: BrandingSettings,
): boolean => getEffectiveFileSize(slot, values, stored) !== undefined;

export const validateTotalFileSize = (totalBytes: number): string | undefined =>
  totalBytes > BRANDING_TOTAL_MAX_BYTES
    ? `All files together must be ${BRANDING_TOTAL_MAX_BYTES / 1024} KiB or smaller.`
    : undefined;

export const validateRequiredSlot = (
  slot: BrandingSlot,
  values: BrandingFormValues,
  stored?: BrandingSettings,
): string | undefined => {
  const { requires, label } = BRANDING_SLOT_INFO[slot];
  if (
    requires &&
    hasEffectiveFile(slot, values, stored) &&
    !hasEffectiveFile(requires, values, stored)
  ) {
    return `${label} requires a ${BRANDING_SLOT_INFO[requires].label.toLowerCase()}.`;
  }
  return undefined;
};

export const hasAnyBrandValue = (values: BrandingFormValues, stored?: BrandingSettings): boolean =>
  !!values.productName.trim() ||
  !!values.portalName.trim() ||
  !!values.aboutText.trim() ||
  BRANDING_SLOTS.some((slot) => hasEffectiveFile(slot, values, stored));

export const validateBrandingForm = (
  values: BrandingFormValues,
  stored?: BrandingSettings,
): BrandingFormErrors => {
  const errors: BrandingFormErrors = {};
  const setError = (key: keyof BrandingFormErrors, message: string | undefined) => {
    if (message) {
      errors[key] = message;
    }
  };

  setError(
    'productName',
    validateBrandingName('Product name', values.productName, hasAnyBrandValue(values, stored)),
  );
  setError('portalName', validateBrandingName('Portal name', values.portalName, false));
  setError('aboutText', validateAboutText(values.aboutText));

  let total = 0;
  BRANDING_SLOTS.forEach((slot) => {
    const file = values.files[slot];
    setError(
      slot,
      (file && validateBrandingFile(slot, file)) || validateRequiredSlot(slot, values, stored),
    );
    total += getEffectiveFileSize(slot, values, stored) ?? 0;
  });
  setError('total', validateTotalFileSize(total));
  return errors;
};

export const isWideLogo = (naturalWidth: number, naturalHeight: number): boolean =>
  naturalHeight > 0 && naturalWidth / naturalHeight > BRANDING_WIDE_LOGO_RATIO;

export const getInitialFormValues = (stored?: BrandingSettings): BrandingFormValues => ({
  productName: stored?.productName ?? '',
  portalName: stored?.portalName ?? '',
  aboutText: stored?.aboutText ?? '',
  files: {},
  removed: [],
});

export const isBrandingFormDirty = (
  values: BrandingFormValues,
  stored?: BrandingSettings,
): boolean => {
  const initial = getInitialFormValues(stored);
  return (
    values.productName !== initial.productName ||
    values.portalName !== initial.portalName ||
    values.aboutText !== initial.aboutText ||
    Object.keys(values.files).length > 0 ||
    values.removed.length > 0
  );
};

/**
 * FormData payload for PUT /core-bff/api/v1/branding: text fields on every request, one upload
 * part per newly picked file, and a remove entry for each cleared slot without a replacement file.
 */
export const buildBrandingFormData = (values: BrandingFormValues): FormData => {
  const formData = new FormData();
  formData.append('productName', values.productName.trim());
  formData.append('portalName', values.portalName.trim());
  formData.append('aboutText', normalizeAboutText(values.aboutText));
  BRANDING_SLOTS.forEach((slot) => {
    const file = values.files[slot];
    if (file) {
      formData.append(slot, file, file.name);
    } else if (values.removed.includes(slot)) {
      formData.append('remove', slot);
    }
  });
  return formData;
};
