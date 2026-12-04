/**
 * @jest-environment node
 */
import { PAGE_BRANDING, brandOr, readPageBranding } from '../branding';

describe('branding outside a browser', () => {
  it('loads without a document and reports no brand', () => {
    expect(typeof document).toBe('undefined');
    expect(PAGE_BRANDING).toBeUndefined();
    expect(readPageBranding()).toBeUndefined();
    expect(brandOr('OpenShift AI')).toBe('OpenShift AI');
  });
});
