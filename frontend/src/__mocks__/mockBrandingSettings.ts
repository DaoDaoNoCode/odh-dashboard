import { BrandingSettings } from '#~/pages/brandingSettings/types';

export const mockBrandingSettings = ({
  productName = 'Acme AI Cloud',
  portalName = '',
  aboutText = '',
  files = {
    logoLight: {
      key: 'logo-light.svg',
      contentType: 'image/svg+xml',
      size: 2048,
      sha256: '3a6eb0790f39ac87c94f3856b2dd2c5d110e6811602261a9a923d3bb23adc8b7',
    },
  },
  resourceVersion = '123456',
  changedBy = 'admin-user',
  changedAt = '2026-12-04T10:15:00Z',
  managedExternally = false,
  status = { state: 'Live', message: '' },
}: Partial<BrandingSettings> = {}): BrandingSettings => ({
  productName,
  portalName,
  aboutText,
  files,
  resourceVersion,
  changedBy,
  changedAt,
  managedExternally,
  status,
});

/** Mock GET payload for the empty brand ConfigMap the dashboard operator creates. */
export const mockEmptyBrandingSettings = (): BrandingSettings =>
  mockBrandingSettings({
    productName: '',
    files: {},
    resourceVersion: '1',
    changedBy: '',
    changedAt: '',
    status: { state: 'None', message: '' },
  });
