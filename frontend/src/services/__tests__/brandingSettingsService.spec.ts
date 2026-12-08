import axios from '@odh-dashboard/ui-core/utilities/axios';
import { mockBrandingSettings } from '#~/__mocks__/mockBrandingSettings';
import {
  BrandingApiError,
  getBrandingFileUrl,
  getBrandingSettings,
  resetBrandingSettings,
  saveBrandingSettings,
} from '#~/services/brandingSettingsService';

jest.mock('@odh-dashboard/ui-core/utilities/axios', () => ({
  __esModule: true,
  default: { get: jest.fn(), put: jest.fn(), delete: jest.fn() },
}));

const mockedAxios = jest.mocked(axios);

const httpError = (status: number, message?: string) =>
  Object.assign(new Error(`Request failed with status code ${status}`), {
    response: { status, data: message ? { error: { code: 'X', message } } : undefined },
  });

describe('brandingSettingsService', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('gets the settings without an envelope', async () => {
    const settings = mockBrandingSettings();
    mockedAxios.get.mockResolvedValue({ data: settings });
    const controller = new AbortController();

    await expect(getBrandingSettings(controller.signal)).resolves.toStrictEqual(settings);
    expect(mockedAxios.get).toHaveBeenCalledWith('/core-bff/api/v1/branding/default/settings', {
      signal: controller.signal,
    });
  });

  it('keeps the HTTP status of a failed GET', async () => {
    mockedAxios.get.mockRejectedValue(httpError(404));

    const error = await getBrandingSettings().catch((e) => e);
    expect(error).toBeInstanceOf(BrandingApiError);
    expect(error.status).toBe(404);
    expect(error.message).toBe('Request failed with status code 404');
  });

  it('puts the form data with If-Match', async () => {
    const saved = mockBrandingSettings({ status: { state: 'Loading', message: '' } });
    mockedAxios.put.mockResolvedValue({ data: saved });
    const formData = new FormData();

    await expect(saveBrandingSettings(formData, '42')).resolves.toStrictEqual(saved);
    expect(mockedAxios.put).toHaveBeenCalledWith(
      '/core-bff/api/v1/branding/default/settings',
      formData,
      {
        headers: { 'If-Match': '42' },
      },
    );
  });

  it('omits If-Match when nothing is stored', async () => {
    mockedAxios.put.mockResolvedValue({ data: mockBrandingSettings() });
    await saveBrandingSettings(new FormData());
    expect(mockedAxios.put).toHaveBeenCalledWith(
      '/core-bff/api/v1/branding/default/settings',
      expect.anything(),
      {
        headers: {},
      },
    );
  });

  it.each([400, 409, 413])('passes on the BFF message of a %d answer', async (status) => {
    mockedAxios.put.mockRejectedValue(httpError(status, 'logoLight: the SVG is not accepted'));

    const error = await saveBrandingSettings(new FormData(), '1').catch((e) => e);
    expect(error).toBeInstanceOf(BrandingApiError);
    expect(error.status).toBe(status);
    expect(error.message).toBe('logoLight: the SVG is not accepted');
  });

  it('passes on the message of a save the cluster refused for the caller', async () => {
    mockedAxios.put.mockRejectedValue(
      httpError(403, 'your account is not allowed to change the brand settings'),
    );
    await expect(saveBrandingSettings(new FormData(), '1')).rejects.toMatchObject({
      status: 403,
      message: 'your account is not allowed to change the brand settings',
    });
  });

  it('deletes with If-Match', async () => {
    mockedAxios.delete.mockResolvedValue({ status: 204 });
    await expect(resetBrandingSettings('7')).resolves.toBeUndefined();
    expect(mockedAxios.delete).toHaveBeenCalledWith('/core-bff/api/v1/branding/default/settings', {
      headers: { 'If-Match': '7' },
    });
  });

  it('wraps a failed DELETE', async () => {
    mockedAxios.delete.mockRejectedValue(httpError(409, 'changed since loaded'));
    await expect(resetBrandingSettings('7')).rejects.toMatchObject({
      status: 409,
      message: 'changed since loaded',
    });
  });

  it('builds the file URL with the hash', () => {
    expect(getBrandingFileUrl('portalFavicon', 'abc')).toBe(
      '/core-bff/api/v1/branding/default/settings/files/portalFavicon?v=abc',
    );
  });
});
