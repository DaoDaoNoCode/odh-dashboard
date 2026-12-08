import {
  BRANDING_ELEMENT_ID,
  brandOr,
  getBrandLogo,
  getDisplayProductName,
  readPageBranding,
  readPageBrandingStamp,
  toPageBranding,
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
      favicon: '/branding/abc/favicon.svg',
    });
  });
});

describe('toPageBranding', () => {
  it('reads the page object of the brand read API answer', () => {
    expect(toPageBranding({ appName: 'Acme', favicon: '/f.svg', other: 1 })).toEqual({
      appName: 'Acme',
      favicon: '/f.svg',
    });
    expect(toPageBranding({ appName: ' ' })).toBeUndefined();
    expect(toPageBranding(null)).toBeUndefined();
    expect(toPageBranding(['Acme'])).toBeUndefined();
  });
});

describe('readPageBranding aboutText', () => {
  it('keeps the About text as given, line breaks and markup-like characters included', () => {
    const aboutText = 'About Acme.\n\n</script><img src=x onerror=alert(1)>';
    expect(readPageBranding(docWith(JSON.stringify({ appName: 'Acme', aboutText })))).toEqual({
      appName: 'Acme',
      aboutText,
    });
  });

  it.each([7, null, true, ['About'], { text: 'About' }, '', '   '])(
    'ignores an About text that is not a non-empty string: %p',
    (aboutText) => {
      expect(readPageBranding(docWith(JSON.stringify({ appName: 'Acme', aboutText })))).toEqual({
        appName: 'Acme',
      });
    },
  );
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

describe('readPageBrandingStamp', () => {
  it('reads the ETag and revision core-bff stamps next to the brand', () => {
    expect(
      readPageBrandingStamp(
        docWith(JSON.stringify({ appName: 'Acme', etag: '"0a1b"', revision: 3 })),
      ),
    ).toEqual({ etag: '"0a1b"', revision: 3 });
  });

  it('is empty without a stamp, and leaves out malformed fields', () => {
    expect(readPageBrandingStamp(docWith(null))).toEqual({});
    expect(readPageBrandingStamp(undefined)).toEqual({});
    expect(readPageBrandingStamp(docWith('{'))).toEqual({});
    expect(readPageBrandingStamp(docWith(JSON.stringify({ appName: 'Acme' })))).toEqual({});
    expect(readPageBrandingStamp(docWith(JSON.stringify({ etag: 7, revision: -1 })))).toEqual({});
    expect(readPageBrandingStamp(docWith(JSON.stringify({ revision: 1.5 })))).toEqual({});
  });

  it('keeps the stamp out of the brand', () => {
    expect(
      readPageBranding(docWith(JSON.stringify({ appName: 'Acme', etag: '"0a1b"', revision: 3 }))),
    ).toEqual({ appName: 'Acme' });
  });
});
