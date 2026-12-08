/* eslint-disable prefer-destructuring */
// Bundlers usually replace each process.env.X with a compile-time literal; destructuring those lookups often prevents that substitution.

/**
 * Branding payload the server places in the page markup (RHAISTRAT-3163 proof of concept).
 *
 * On branded deployments, core-bff injects a `<script id="branding-json" type="application/json">`
 * element into `index.html`. If the tag is missing, consumers keep build-time defaults and
 * installs without branding act like releases from before this capability shipped.
 */
export type PageBranding = {
  /** Human-readable title for the active surface—portal chrome and dashboard each expose their own value. */
  appName?: string;
  /** Plain-text About dialog paragraph set by the admin; only the dashboard brand carries it. Never markup. */
  aboutText?: string;
  logoLight?: string;
  logoDark?: string;
  /** Tab icon URL; open pages set it on the favicon link when the brand changes. */
  favicon?: string;
};

export const BRANDING_ELEMENT_ID = 'branding-json';

const BRANDING_KEYS: (keyof PageBranding)[] = [
  'appName',
  'aboutText',
  'logoLight',
  'logoDark',
  'favicon',
];

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/**
 * Keeps the known string fields of a branding object (the stamped JSON, or `page` in the brand read
 * API answer); undefined when none is set.
 */
export const toPageBranding = (value: unknown): PageBranding | undefined => {
  if (!isRecord(value)) {
    return undefined;
  }
  const brand: PageBranding = {};
  BRANDING_KEYS.forEach((key) => {
    const field = value[key];
    if (typeof field === 'string' && field.trim()) {
      brand[key] = field;
    }
  });
  return Object.keys(brand).length > 0 ? brand : undefined;
};

// Outside a browser (for example Node tooling that imports this module) `document` does not exist.
const pageDocument = (): Document | undefined =>
  typeof document === 'undefined' ? undefined : document;

/** The parsed branding JSON of doc; undefined when the element is absent or not JSON. */
const readStampedJSON = (doc: Document | undefined): unknown => {
  const text = doc?.getElementById(BRANDING_ELEMENT_ID)?.textContent;
  if (!text) {
    return undefined;
  }
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
};

/** Reads branding from the embedded JSON script tag; yields undefined when the element is absent or JSON parsing fails. */
export const readPageBranding = (
  doc: Document | undefined = pageDocument(),
): PageBranding | undefined => toPageBranding(readStampedJSON(doc));

/**
 * The read API answer core-bff rendered the page from, as it stamps it next to the brand: the
 * answer's ETag and the stored brand's revision. Pages start their live checks from it.
 */
export type PageBrandingStamp = { etag?: string; revision?: number };

/** Reads the stamp from the branding JSON; fields that are missing or malformed are left out. */
export const readPageBrandingStamp = (
  doc: Document | undefined = pageDocument(),
): PageBrandingStamp => {
  const value = readStampedJSON(doc);
  if (!isRecord(value)) {
    return {};
  }
  const { etag, revision } = value;
  return {
    ...(typeof etag === 'string' && etag ? { etag } : {}),
    ...(typeof revision === 'number' && Number.isSafeInteger(revision) && revision >= 0
      ? { revision }
      : {}),
  };
};

/**
 * Page branding captured on first import of this module (undefined when no document is available).
 * Acts as the implicit default for getDisplayProductName, brandOr, and getBrandLogo; deliberately
 * omitted from the utilities barrel export.
 */
export const PAGE_BRANDING: PageBranding | undefined = readPageBranding();

/** The stamp read with PAGE_BRANDING; empty for a page without one. */
export const PAGE_BRANDING_STAMP: PageBrandingStamp = readPageBrandingStamp();

/**
 * Build-time product identifier. Use where code must know the installed product—support paths,
 * certification copy, or feature gates—not for strings rendered in the UI.
 */
export const PRODUCT_IDENTITY_NAME = process.env.ODH_PRODUCT_NAME ?? '';

/** Visible product name: branded appName when present, else PRODUCT_IDENTITY_NAME from the build. */
export const getDisplayProductName = (brand: PageBranding | undefined = PAGE_BRANDING): string =>
  brand?.appName || PRODUCT_IDENTITY_NAME;

/**
 * When branding includes appName, swaps canonical product strings (e.g. "OpenShift AI") for that value;
 * without branding, returns the caller-supplied fallback as-is.
 */
export const brandOr = (
  fallback: string,
  brand: PageBranding | undefined = PAGE_BRANDING,
): string => brand?.appName || fallback;

/**
 * Masthead logo URL for the requested light or dark theme; undefined when that variant is missing so
 * callers can use bundled assets. If no dark file exists, core-bff duplicates the light logo into logoDark.
 */
export const getBrandLogo = (
  theme: 'light' | 'dark',
  brand: PageBranding | undefined = PAGE_BRANDING,
): string | undefined => (theme === 'dark' ? brand?.logoDark : brand?.logoLight);
