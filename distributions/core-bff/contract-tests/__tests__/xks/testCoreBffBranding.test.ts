/**
 * @jest-environment node
 */
import { apiClient, apiSchema, expectError } from '../helpers';

// RHAISTRAT-3163 POC — xKS contract jobs start with --enable-branding-admin-api; this spec still
// checks platform gating: on xKS, admin branding routes stay unavailable even when that flag is set.
// Without --branding-ui core-bff keeps no brand loader, so the read route is not served either.

describe('Core BFF Branding Settings - XKS Platform', () => {
  it.each([
    ['GET brand', () => apiClient.get('/api/v1/branding/default')],
    ['GET', () => apiClient.get('/api/v1/branding/default/settings')],
    ['DELETE', () => apiClient.delete('/api/v1/branding/default/settings')],
    ['GET file', () => apiClient.get('/api/v1/branding/default/settings/files/logoLight')],
  ])('should not serve %s', async (_label, call) => {
    const error = expectError(await call(), 404);
    expect(error).toMatchContract(apiSchema, {
      ref: '#/components/responses/BFFNotFound/content/application~1json/schema',
      status: 404,
    });
  });
});
