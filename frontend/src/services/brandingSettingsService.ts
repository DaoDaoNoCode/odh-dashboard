import axios from '@odh-dashboard/ui-core/utilities/axios';
import { BrandingSettings, BrandingSlot } from '#~/pages/brandingSettings/types';

/** Brand settings; the URL names no brand, core-bff decides which brand it edits. */
const BRANDING_URL = '/core-bff/api/v1/branding/settings';

/** Raised when a branding endpoint call fails; includes HTTP status so callers can react to 403, 404 and 409. */
export class BrandingApiError extends Error {
  status?: number;

  constructor(message: string, status?: number) {
    super(message);
    this.name = 'BrandingApiError';
    this.status = status;
  }
}

type HttpErrorLike = {
  message?: string;
  response?: { status?: number; data?: { error?: { message?: string } } };
};

const isHttpErrorLike = (e: unknown): e is HttpErrorLike => typeof e === 'object' && e !== null;

const toBrandingApiError = (e: unknown): BrandingApiError => {
  if (isHttpErrorLike(e)) {
    return new BrandingApiError(
      e.response?.data?.error?.message ?? e.message ?? 'Unknown error',
      e.response?.status,
    );
  }
  return new BrandingApiError(String(e));
};

const ifMatchHeaders = (resourceVersion?: string): Record<string, string> =>
  resourceVersion ? { 'If-Match': resourceVersion } : {};

export const getBrandingSettings = (signal?: AbortSignal): Promise<BrandingSettings> =>
  axios
    .get<BrandingSettings>(BRANDING_URL, { signal })
    .then((response) => response.data)
    .catch((e) => {
      throw toBrandingApiError(e);
    });

export const saveBrandingSettings = (
  formData: FormData,
  resourceVersion?: string,
): Promise<BrandingSettings> =>
  axios
    .put<BrandingSettings>(BRANDING_URL, formData, { headers: ifMatchHeaders(resourceVersion) })
    .then((response) => response.data)
    .catch((e) => {
      throw toBrandingApiError(e);
    });

export const resetBrandingSettings = (resourceVersion?: string): Promise<void> =>
  axios
    .delete(BRANDING_URL, { headers: ifMatchHeaders(resourceVersion) })
    .then(() => undefined)
    .catch((e) => {
      throw toBrandingApiError(e);
    });

/** Client-visible URL for a saved branding file; appending v=sha256 invalidates cached copies when the file changes. */
export const getBrandingFileUrl = (slot: BrandingSlot, sha256: string): string =>
  `${BRANDING_URL}/files/${slot}?v=${encodeURIComponent(sha256)}`;
