/**
 * @jest-environment node
 */
import {
  apiClient,
  apiSchema,
  expectError,
  expectSuccess,
  restrictedClient,
  unauthenticatedClient,
} from '../helpers';

// Branding API coverage for the RHAISTRAT-3163 proof of concept. OpenShift contract tests bring up
// the BFF with --enable-branding-admin-api (the settings routes) and --branding-ui=dashboard (the
// read route and the brand files). Mock mode creates the empty brand ConfigMap the dashboard
// operator creates.

const BRAND_PATH = '/api/v1/branding/default';
const PATH = `${BRAND_PATH}/settings`;
const BOUNDARY = 'contract-test-boundary';
const LOGO =
  '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>';

type Part = { name: string; value: string; filename?: string };

const multipart = (parts: Part[]): string =>
  `${parts
    .map(({ name, value, filename }) =>
      filename
        ? `--${BOUNDARY}\r\nContent-Disposition: form-data; name="${name}"; filename="${filename}"\r\n` +
          `Content-Type: application/octet-stream\r\n\r\n${value}\r\n`
        : `--${BOUNDARY}\r\nContent-Disposition: form-data; name="${name}"\r\n\r\n${value}\r\n`,
    )
    .join('')}--${BOUNDARY}--\r\n`;

const save = (parts: Part[], ifMatch?: string) =>
  apiClient.put(PATH, multipart(parts), {
    headers: {
      'Content-Type': `multipart/form-data; boundary=${BOUNDARY}`,
      ...(ifMatch ? { 'If-Match': ifMatch } : {}),
    },
  });

type BrandBody = {
  brand: string;
  version: string;
  status: { state: string };
  page?: { appName: string; logoLight?: string };
};

type BrandingBody = {
  productName: string;
  resourceVersion: string;
  files: Record<string, { key: string }>;
  status: { state: string };
};

describe('Core BFF Branding Settings - OpenShift Platform', () => {
  let resourceVersion = '';

  it('should require authentication', async () => {
    expectError(await unauthenticatedClient.get(PATH), 401);
  });

  it('should refuse non-admin callers', async () => {
    const error = expectError(await restrictedClient.get(PATH), 403);
    expect(error).toMatchContract(apiSchema, {
      ref: '#/components/responses/BFFForbidden/content/application~1json/schema',
      status: 403,
    });
    expectError(await restrictedClient.delete(PATH), 403);
  });

  it('should describe every status state the BFF reports', () => {
    const ref = '#/components/schemas/BrandingStatus';
    for (const state of ['None', 'Live', 'Loading', 'Invalid', 'Stored']) {
      expect({ state, message: '' }).toMatchContract(apiSchema, { ref });
    }
  });

  it('should report no brand before one is saved', async () => {
    const result = await apiClient.get(PATH);
    expect(result).toMatchContract(apiSchema, {
      ref: '#/components/schemas/BrandingSettings',
      status: 200,
    });
    const body = expectSuccess(result).response.data as BrandingBody;
    expect(body.status.state).toBe('None');
    expect(body.resourceVersion).not.toBe('');
    expect(body.files).toEqual({});
    resourceVersion = body.resourceVersion;
  });

  it('should only know the default brand', async () => {
    expectError(await apiClient.get('/api/v1/branding/acme/settings'), 404);
    expectError(await apiClient.get('/api/v1/branding/acme'), 404);
  });

  it('should save a brand and answer with the GET body', async () => {
    const result = await save(
      [
        { name: 'productName', value: 'Acme AI Cloud' },
        { name: 'aboutText', value: 'Acme AI Cloud for Acme.' },
        { name: 'logoLight', value: LOGO, filename: 'acme.svg' },
      ],
      resourceVersion,
    );
    expect(result).toMatchContract(apiSchema, {
      ref: '#/components/schemas/BrandingSettings',
      status: 200,
    });
    const body = expectSuccess(result).response.data as BrandingBody;
    expect(body.productName).toBe('Acme AI Cloud');
    expect(body.files.logoLight.key).toBe('logo-light.svg');
    expect(body.status.state).toBe('Live');
    expect(body.resourceVersion).not.toBe('');
    resourceVersion = body.resourceVersion;

    const read = expectSuccess(await apiClient.get(PATH)).response.data;
    expect(read).toEqual(body);
  });

  it('should serve the saved brand without a restart', async () => {
    const result = await apiClient.get(BRAND_PATH);
    expect(result).toMatchContract(apiSchema, { ref: '#/components/schemas/Brand', status: 200 });
    const brand = expectSuccess(result).response.data as BrandBody;
    expect(brand.brand).toBe('default');
    expect(brand.version).toBe(resourceVersion);
    expect(brand.status.state).toBe('Live');
    expect(brand.page?.appName).toBe('Acme AI Cloud');
    expect(brand.page?.logoLight).toMatch(/^\/branding\/default\/logo-light\.svg\?v=[0-9a-f]{16}$/);
    // Any signed-in user may read the brand; only the settings need an admin.
    expectSuccess(await restrictedClient.get(BRAND_PATH));
  });

  it('should answer an unchanged brand with 304 for its ETag', async () => {
    // Open pages ask about every 30 seconds with the ETag of the brand they show.
    const { response } = expectSuccess(await apiClient.get(BRAND_PATH));
    const { etag } = response.headers;
    expect(etag).toMatch(/^"[0-9a-f]{32}"$/);
    const unchanged = expectError(
      await apiClient.get(BRAND_PATH, { headers: { 'If-None-Match': etag } }),
      304,
    );
    expect(unchanged.headers?.etag).toBe(etag);
    expectSuccess(await apiClient.get(BRAND_PATH, { headers: { 'If-None-Match': '"other"' } }));
  });

  it('should cache a brand file only under the version its ETag names', async () => {
    const brand = expectSuccess(await apiClient.get(BRAND_PATH)).response.data as BrandBody;
    const url = brand.page?.logoLight ?? '';
    const version = new URL(url, 'http://localhost').searchParams.get('v') ?? '';
    expect(version).toMatch(/^[0-9a-f]{16}$/);
    const { response } = expectSuccess(await apiClient.get(url));
    expect(response.data).toBe(LOGO);
    expect(response.headers['content-security-policy']).toContain('sandbox');
    expect(response.headers.etag).toBe(`"${version}"`);
    expect(response.headers['cache-control']).toContain('immutable');
    const unversioned = expectSuccess(await apiClient.get(url.split('?')[0])).response;
    expect(unversioned.headers['cache-control']).toContain('no-store');
  });

  it('should serve a stored file with safe headers', async () => {
    const { response } = expectSuccess(await apiClient.get(`${PATH}/files/logoLight`));
    expect(response.headers['content-type']).toBe('image/svg+xml');
    expect(response.headers['x-content-type-options']).toBe('nosniff');
    expect(response.headers['content-security-policy']).toContain('sandbox');
    expect(response.headers['cross-origin-resource-policy']).toBe('same-origin');
    expect(response.headers['cache-control']).toContain('no-store');
    expect(response.data).toBe(LOGO);

    expectError(await apiClient.get(`${PATH}/files/logoDark`), 404);
    expectError(await apiClient.get(`${PATH}/files/background`), 404);
  });

  it('should refuse an invalid brand with a field-level message', async () => {
    const error = expectError(
      await save(
        [
          { name: 'productName', value: 'Acme' },
          {
            name: 'logoDark',
            value: '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>',
            filename: 'dark.svg',
          },
        ],
        resourceVersion,
      ),
      400,
    );
    expect(error).toMatchContract(apiSchema, {
      ref: '#/components/responses/BrandingBadRequest/content/application~1json/schema',
      status: 400,
    });
    expect((error.data as { error: { message: string } }).error.message).toMatch(/^logoDark: /);

    const pairError = expectError(
      await save(
        [
          { name: 'productName', value: 'Acme' },
          { name: 'remove', value: 'logoLight' },
          { name: 'logoDark', value: LOGO, filename: 'dark.svg' },
        ],
        resourceVersion,
      ),
      400,
    );
    expect((pairError.data as { error: { message: string } }).error.message).toMatch(
      /^logoLight: /,
    );

    const nameError = expectError(
      await save([{ name: 'productName', value: 'Acme <b>' }], resourceVersion),
      400,
    );
    expect((nameError.data as { error: { message: string } }).error.message).toMatch(
      /^productName: /,
    );
  });

  it('should refuse a stale or missing If-Match', async () => {
    const stale = expectError(await save([{ name: 'productName', value: 'Acme' }], '1'), 409);
    expect(stale).toMatchContract(apiSchema, {
      ref: '#/components/responses/BrandingConflict/content/application~1json/schema',
      status: 409,
    });
    expectError(await save([{ name: 'productName', value: 'Acme' }]), 409);
  });

  it('should refuse a body that is not multipart', async () => {
    expectError(
      await apiClient.put(
        PATH,
        { productName: 'Acme' },
        { headers: { 'If-Match': resourceVersion } },
      ),
      415,
    );
  });

  it('should reset to the defaults', async () => {
    expectError(await apiClient.delete(PATH, { headers: { 'If-Match': '1' } }), 409);
    const { response } = expectSuccess(
      await apiClient.delete(PATH, { headers: { 'If-Match': resourceVersion } }),
    );
    expect(response.status).toBe(204);

    const body = expectSuccess(await apiClient.get(PATH)).response.data as BrandingBody;
    expect(body.status.state).toBe('None');
    // The ConfigMap stays, empty.
    expect(body.resourceVersion).not.toBe('');
    expect(body.files).toEqual({});

    const brand = expectSuccess(await apiClient.get(BRAND_PATH)).response.data as BrandBody;
    expect(brand.page).toBeUndefined();
  });
});
