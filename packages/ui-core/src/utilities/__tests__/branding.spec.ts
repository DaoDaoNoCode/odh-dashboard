import { brandOr, getBrandLogo, getDisplayProductName, type PageBranding } from '../branding';

/** PAGE_BRANDING as the module reads it on first import, from a page whose brand block holds text. */
const pageBrandingOf = (text: string | null): PageBranding | undefined => {
  document.head.replaceChildren();
  if (text !== null) {
    const script = document.createElement('script');
    script.id = 'branding-json';
    script.type = 'application/json';
    script.textContent = text;
    document.head.appendChild(script);
  }
  let brand: PageBranding | undefined;
  jest.isolateModules(() => {
    brand = jest.requireActual<typeof import('../branding')>('../branding').PAGE_BRANDING;
  });
  return brand;
};

describe('PAGE_BRANDING', () => {
  it('is undefined without a brand block', () => {
    expect(pageBrandingOf(null)).toBeUndefined();
  });

  it('is undefined for invalid JSON or a non-object', () => {
    expect(pageBrandingOf('{')).toBeUndefined();
    expect(pageBrandingOf('[]')).toBeUndefined();
    expect(pageBrandingOf('"Acme"')).toBeUndefined();
    expect(pageBrandingOf('{}')).toBeUndefined();
  });

  it('keeps only known non-empty string fields', () => {
    expect(
      pageBrandingOf(
        JSON.stringify({
          appName: 'Acme Model Portal',
          logoLight: '/branding/logo-light.svg',
          logoDark: '',
          favicon: '/branding/favicon.svg',
          productName: 'Acme AI Cloud',
          extra: 'ignored',
        }),
      ),
    ).toEqual({
      appName: 'Acme Model Portal',
      logoLight: '/branding/logo-light.svg',
      favicon: '/branding/favicon.svg',
    });
  });
});

describe('PAGE_BRANDING aboutText', () => {
  it('keeps the About text as given, line breaks and markup-like characters included', () => {
    const aboutText = 'About Acme.\n\n</script><img src=x onerror=alert(1)>';
    expect(pageBrandingOf(JSON.stringify({ appName: 'Acme', aboutText }))).toEqual({
      appName: 'Acme',
      aboutText,
    });
  });

  it.each([7, null, true, ['About'], { text: 'About' }, '', '   '])(
    'ignores an About text that is not a non-empty string: %p',
    (aboutText) => {
      expect(pageBrandingOf(JSON.stringify({ appName: 'Acme', aboutText }))).toEqual({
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
