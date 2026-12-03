import {
  BRANDING_ELEMENT_ID,
  brandOr,
  getBrandLogo,
  getDisplayProductName,
  readPageBranding,
} from '../branding';

const docWith = (text: string | null): Document => {
  const doc = document.implementation.createHTMLDocument('t');
  if (text !== null) {
    const script = doc.createElement('script');
    script.id = BRANDING_ELEMENT_ID;
    script.type = 'application/json';
    script.textContent = text;
    doc.head.appendChild(script);
  }
  return doc;
};

describe('readPageBranding', () => {
  it('returns undefined without a brand block', () => {
    expect(readPageBranding(docWith(null))).toBeUndefined();
    expect(readPageBranding(undefined)).toBeUndefined();
  });

  it('returns undefined for invalid JSON or a non-object', () => {
    expect(readPageBranding(docWith('{'))).toBeUndefined();
    expect(readPageBranding(docWith('[]'))).toBeUndefined();
    expect(readPageBranding(docWith('"Acme"'))).toBeUndefined();
    expect(readPageBranding(docWith('{}'))).toBeUndefined();
  });

  it('keeps only known non-empty string fields', () => {
    expect(
      readPageBranding(
        docWith(
          JSON.stringify({
            appName: 'Acme Model Portal',
            logoLight: '/branding/abc/logo-light.svg',
            logoDark: '',
            favicon: '/branding/abc/favicon.svg',
            productName: 'Acme AI Cloud',
            extra: 'ignored',
          }),
        ),
      ),
    ).toEqual({
      appName: 'Acme Model Portal',
      logoLight: '/branding/abc/logo-light.svg',
    });
  });
});

describe('name helpers', () => {
  it('uses the app name, then the build value', () => {
    expect(getDisplayProductName({ appName: 'Portal' })).toBe('Portal');
    expect(getDisplayProductName({ logoLight: '/l.svg' })).toBe(process.env.ODH_PRODUCT_NAME ?? '');
    expect(getDisplayProductName(undefined)).toBe(process.env.ODH_PRODUCT_NAME ?? '');
  });

  it('brandOr keeps the literal unless the brand has a name', () => {
    expect(brandOr('OpenShift AI', undefined)).toBe('OpenShift AI');
    expect(brandOr('OpenShift AI', { logoLight: '/l.svg' })).toBe('OpenShift AI');
    expect(brandOr('OpenShift AI', { appName: 'Acme AI Cloud' })).toBe('Acme AI Cloud');
  });
});

describe('getBrandLogo', () => {
  it('returns undefined without a brand logo so callers keep their default', () => {
    expect(getBrandLogo('light', undefined)).toBeUndefined();
    expect(getBrandLogo('dark', { appName: 'Acme' })).toBeUndefined();
  });

  it('returns the logo for the theme as the page gives it', () => {
    expect(getBrandLogo('light', { logoLight: '/l.svg', logoDark: '/d.svg' })).toBe('/l.svg');
    expect(getBrandLogo('dark', { logoLight: '/l.svg', logoDark: '/d.svg' })).toBe('/d.svg');
    expect(getBrandLogo('dark', { logoLight: '/l.svg' })).toBeUndefined();
  });
});
