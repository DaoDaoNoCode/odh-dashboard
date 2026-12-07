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

/**
 * For a light logo slot: an error while its dark logo has a file and the light logo has none. The
 * error sits on the light logo field, where the admin adds the missing file, as core-bff reports it.
 */
export const validateRequiredSlot = (
  slot: BrandingSlot,
  values: BrandingFormValues,
  stored?: BrandingSettings,
): string | undefined => {
  const darkSlot = BRANDING_SLOTS.find((s) => BRANDING_SLOT_INFO[s].requires === slot);
  if (
    darkSlot &&
    hasEffectiveFile(darkSlot, values, stored) &&
    !hasEffectiveFile(slot, values, stored)
  ) {
    const light = BRANDING_SLOT_INFO[slot].label;
    const dark = BRANDING_SLOT_INFO[darkSlot].label.toLowerCase();
    return `${light} is required while a ${dark} is set. Add a ${light.toLowerCase()} or remove the ${dark}.`;
  }
  return undefined;
};

export const hasAnyBrandValue = (values: BrandingFormValues, stored?: BrandingSettings): boolean =>
  !!values.productName.trim() ||
  !!values.portalName.trim() ||
  !!values.aboutText.trim() ||
  BRANDING_SLOTS.some((slot) => hasEffectiveFile(slot, values, stored));

/**
 * Whether the brand ConfigMap holds a brand. The ConfigMap itself always exists (the dashboard
 * operator creates it empty), so its resourceVersion says nothing about whether a brand is stored.
 */
export const hasStoredBrand = (stored: BrandingSettings): boolean =>
  !!stored.productName ||
  !!stored.portalName ||
  !!stored.aboutText ||
  BRANDING_SLOTS.some((slot) => !!stored.files[slot]);

/**
 * Whether the brand ConfigMap holds anything Reset would clear: a brand, or data core-bff refused,
 * such as only unknown keys, which shows no values on the page.
 */
export const hasStoredData = (stored: BrandingSettings): boolean =>
  hasStoredBrand(stored) || stored.status.state === 'Invalid';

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
    const fileError = file && validateBrandingFile(slot, file);
    setError(slot, fileError || validateRequiredSlot(slot, values, stored));
    // A picked file with its own error is not counted: its slot already says what is wrong.
    if (!fileError) {
      total += getEffectiveFileSize(slot, values, stored) ?? 0;
    }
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
 * FormData payload for PUT /core-bff/api/v1/branding/default/settings: text fields on every request, one upload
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

/** Fields of the form in page order, with the label each shows. */
export const BRANDING_FIELD_ORDER: (keyof BrandingFormErrors)[] = [
  'productName',
  'aboutText',
  'logoLight',
  'logoDark',
  'favicon',
  'portalName',
  'portalLogoLight',
  'portalLogoDark',
  'portalFavicon',
  'total',
];

const BRANDING_TEXT_FIELD_LABELS = {
  productName: 'Product name',
  portalName: 'Portal name',
  aboutText: 'About text',
};

const getBrandingFieldLabel = (field: keyof BrandingFormErrors): string => {
  if (field === 'total') {
    return 'Files';
  }
  if (field === 'productName' || field === 'portalName' || field === 'aboutText') {
    return BRANDING_TEXT_FIELD_LABELS[field];
  }
  return BRANDING_SLOT_INFO[field].label;
};

const toBrandingField = (name: string): keyof BrandingFormErrors | undefined => {
  if (name === 'files') {
    return 'total';
  }
  return BRANDING_FIELD_ORDER.find((field) => field !== 'total' && field === name);
};

/**
 * core-bff starts a refusal with the API field name ("logoLight: the SVG is not accepted"). This
 * returns the form field it belongs to and the message with the field's label instead of the name.
 */
export const parseBrandingServerError = (
  message: string,
): { field?: keyof BrandingFormErrors; message: string } => {
  const match = /^([A-Za-z]+): ([\s\S]+)$/.exec(message);
  const field = match ? toBrandingField(match[1]) : undefined;
  if (!match || !field) {
    return { message };
  }
  const label = getBrandingFieldLabel(field);
  const reason = match[2];
  const text = /^(is|must) /.test(reason) ? `${label} ${reason}` : `${label}: ${reason}`;
  return { field, message: /[.!?]$/.test(text) ? text : `${text}.` };
};

/** The id of the element that takes focus for a field: the text box, or a file field's name box. */
export const getBrandingFieldElementId = (field: keyof BrandingFormErrors): string | undefined => {
  if (field === 'total') {
    return undefined;
  }
  return field === 'productName' || field === 'portalName' || field === 'aboutText'
    ? `branding-${field}`
    : `branding-${field}-filename`;
};
