/**
 * @jest-environment node
 */
import { apiClient, apiSchema, expectError } from '../helpers';

// RHAISTRAT-3163 POC — xKS contract jobs start without --branding-ui, so core-bff keeps no brand
// loader and serves neither the read route nor the admin settings routes. The Go tests cover xKS
// with --branding-ui=dashboard.

describe('Core BFF Branding Settings - XKS Platform', () => {
  it.each([
    ['GET brand', () => apiClient.get('/api/v1/branding/config')],
    ['GET', () => apiClient.get('/api/v1/branding/settings')],
    ['DELETE', () => apiClient.delete('/api/v1/branding/settings')],
    ['GET file', () => apiClient.get('/api/v1/branding/settings/files/logoLight')],
  ])('should not serve %s', async (_label, call) => {
    const error = expectError(await call(), 404);
    expect(error).toMatchContract(apiSchema, {
      ref: '#/components/responses/BFFNotFound/content/application~1json/schema',
      status: 404,
    });
  });
});
