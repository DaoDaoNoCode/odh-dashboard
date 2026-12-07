import { mockBrandingSettings, mockEmptyBrandingSettings } from '#~/__mocks__/mockBrandingSettings';
import { BrandingFormValues } from '#~/pages/brandingSettings/types';
import {
  buildBrandingFormData,
  getAboutTextLength,
  getBrandingFieldElementId,
  getFileExtension,
  hasAnyBrandValue,
  hasStoredBrand,
  hasStoredData,
  isBrandingFormDirty,
  isWideLogo,
  parseBrandingServerError,
  validateAboutText,
  validateBrandingFile,
  validateBrandingForm,
  validateBrandingName,
  validateRequiredSlot,
  validateTotalFileSize,
} from '#~/pages/brandingSettings/utils';

const makeFile = (name: string, size: number, type = 'image/svg+xml'): File => {
  const file = new File(['x'], name, { type });
  Object.defineProperty(file, 'size', { value: size });
  return file;
};

const values = (overrides: Partial<BrandingFormValues> = {}): BrandingFormValues => ({
  productName: '',
  portalName: '',
  aboutText: '',
  files: {},
  removed: [],
  ...overrides,
});

describe('validateBrandingName', () => {
  it('requires a value only when required', () => {
    expect(validateBrandingName('Product name', '   ', true)).toBe('Product name is required.');
    expect(validateBrandingName('Portal name', '', false)).toBeUndefined();
  });

  it('accepts 64 characters after trimming and rejects 65', () => {
    expect(validateBrandingName('Product name', `  ${'a'.repeat(64)}  `, true)).toBeUndefined();
    expect(validateBrandingName('Product name', 'a'.repeat(65), true)).toBe(
      'Product name must be 64 characters or fewer.',
    );
  });

  it('counts code points, not UTF-16 units', () => {
    expect(validateBrandingName('Product name', '\u{1F600}'.repeat(64), true)).toBeUndefined();
  });

  it.each(['Acme <b>', 'Acme > AI', '<script>'])('rejects angle brackets in %s', (name) => {
    expect(validateBrandingName('Product name', name, true)).toBe(
      'Product name cannot contain < or >.',
    );
  });

  it.each(['Acme\tAI', 'Acme\nAI', 'Acme\u0000', 'Acme\u007f'])(
    'rejects control characters in %j',
    (name) => {
      expect(validateBrandingName('Portal name', name, false)).toBe(
        'Portal name cannot contain control characters.',
      );
    },
  );
});

describe('validateAboutText', () => {
  it('allows empty text, new lines and tabs', () => {
    expect(validateAboutText('')).toBeUndefined();
    expect(validateAboutText('Line one\r\nLine\ttwo\n')).toBeUndefined();
  });

  it('allows 1000 characters and rejects 1001', () => {
    expect(validateAboutText('a'.repeat(1000))).toBeUndefined();
    expect(validateAboutText('a'.repeat(1001))).toBe(
      'About text must be 1000 characters or fewer.',
    );
  });

  it('counts CRLF as one character', () => {
    expect(getAboutTextLength('a\r\nb')).toBe(3);
    expect(validateAboutText('a\r\n'.repeat(500))).toBeUndefined();
  });

  it('rejects other control characters', () => {
    expect(validateAboutText('bell\u0007')).toBe(
      'About text cannot contain control characters other than new lines and tabs.',
    );
    expect(validateAboutText('lone\rreturn')).toBeDefined();
  });
});

describe('validateBrandingFile', () => {
  it('returns the lower-case extension', () => {
    expect(getFileExtension('Logo.SVG')).toBe('svg');
    expect(getFileExtension('logo')).toBe('');
  });

  it.each([
    ['logoLight', 'logo.svg'],
    ['logoDark', 'logo.png'],
    ['favicon', 'icon.ico'],
    ['portalFavicon', 'icon.PNG'],
  ] as const)('accepts %s with %s', (slot, name) => {
    expect(validateBrandingFile(slot, makeFile(name, 100))).toBeUndefined();
  });

  it.each([
    ['logoLight', 'logo.ico', 'Light logo must be a .svg, .png file.'],
    ['portalLogoDark', 'logo.jpg', 'Portal dark logo must be a .svg, .png file.'],
    ['favicon', 'icon.gif', 'Tab icon must be a .svg, .png, .ico file.'],
  ] as const)('rejects %s with %s', (slot, name, message) => {
    expect(validateBrandingFile(slot, makeFile(name, 100))).toBe(message);
  });

  it('allows 128 KiB and rejects one byte more', () => {
    expect(validateBrandingFile('logoLight', makeFile('a.svg', 128 * 1024))).toBeUndefined();
    expect(validateBrandingFile('logoLight', makeFile('a.svg', 128 * 1024 + 1))).toBe(
      'Light logo must be 128 KiB or smaller.',
    );
  });
});

describe('validateTotalFileSize', () => {
  it('allows 800 KiB and rejects more', () => {
    expect(validateTotalFileSize(800 * 1024)).toBeUndefined();
    expect(validateTotalFileSize(800 * 1024 + 1)).toBe(
      'All files together must be 800 KiB or smaller.',
    );
  });
});

describe('validateRequiredSlot', () => {
  it('puts the error on the light logo while only a dark logo is set', () => {
    const v = values({ files: { logoDark: makeFile('d.svg', 10) } });
    expect(validateRequiredSlot('logoLight', v)).toBe(
      'Light logo is required while a dark logo is set. Add a light logo or remove the dark logo.',
    );
    expect(validateRequiredSlot('logoDark', v)).toBeUndefined();
  });

  it('uses the stored light logo unless it is removed', () => {
    const stored = mockBrandingSettings();
    const v = values({ files: { logoDark: makeFile('d.svg', 10) } });
    expect(validateRequiredSlot('logoLight', v, stored)).toBeUndefined();
    expect(validateRequiredSlot('logoLight', { ...v, removed: ['logoLight'] }, stored)).toBe(
      'Light logo is required while a dark logo is set. Add a light logo or remove the dark logo.',
    );
  });

  it('counts a stored dark logo', () => {
    const stored = mockBrandingSettings({
      files: {
        ...mockBrandingSettings().files,
        logoDark: { key: 'logo-dark.svg', contentType: 'image/svg+xml', size: 10, sha256: '0' },
      },
    });
    expect(validateRequiredSlot('logoLight', values({ removed: ['logoLight'] }), stored)).toMatch(
      /^Light logo is required/,
    );
  });

  it('applies to the portal logos', () => {
    const v = values({ files: { portalLogoDark: makeFile('d.png', 10) } });
    expect(validateRequiredSlot('portalLogoLight', v)).toBe(
      'Portal light logo is required while a portal dark logo is set. Add a portal light logo or remove the portal dark logo.',
    );
  });
});

describe('validateBrandingForm', () => {
  it('has no errors for an empty form', () => {
    expect(validateBrandingForm(values())).toEqual({});
  });

  it('requires the product name when any brand value is set', () => {
    expect(validateBrandingForm(values({ aboutText: 'About' })).productName).toBe(
      'Product name is required.',
    );
    expect(
      validateBrandingForm(values({ files: { favicon: makeFile('f.ico', 10) } })).productName,
    ).toBe('Product name is required.');
  });

  it('reports file and total errors', () => {
    const big = (name: string) => makeFile(name, 128 * 1024);
    const errors = validateBrandingForm(
      values({
        productName: 'Acme',
        files: {
          logoLight: big('a.svg'),
          logoDark: big('b.svg'),
          favicon: big('c.ico'),
          portalLogoLight: big('d.svg'),
          portalLogoDark: big('e.svg'),
          portalFavicon: big('f.txt'),
        },
      }),
      mockBrandingSettings(),
    );
    expect(errors.portalFavicon).toBe('Portal tab icon must be a .svg, .png, .ico file.');
    expect(errors.total).toBeUndefined();

    const tooMuch = validateBrandingForm(
      values({ productName: 'Acme', files: { logoLight: makeFile('a.svg', 801 * 1024) } }),
    );
    expect(tooMuch.logoLight).toBe('Light logo must be 128 KiB or smaller.');
    expect(tooMuch.total).toBe('All files together must be 800 KiB or smaller.');
  });
});

describe('isWideLogo', () => {
  it.each([
    [800, 100, false],
    [801, 100, true],
    [240, 40, false],
    [100, 0, false],
  ])('%d x %d is wide: %s', (w, h, expected) => {
    expect(isWideLogo(w, h)).toBe(expected);
  });
});

describe('hasStoredBrand', () => {
  it('is false for the empty brand ConfigMap even though it has a resourceVersion', () => {
    const empty = mockEmptyBrandingSettings();
    expect(empty.resourceVersion).not.toBe('');
    expect(hasStoredBrand(empty)).toBe(false);
  });

  it('is true when any text or file is stored', () => {
    expect(hasStoredBrand(mockBrandingSettings())).toBe(true);
    expect(hasStoredBrand({ ...mockEmptyBrandingSettings(), aboutText: 'About' })).toBe(true);
    expect(
      hasStoredBrand({
        ...mockEmptyBrandingSettings(),
        files: mockBrandingSettings().files,
      }),
    ).toBe(true);
  });
});

describe('hasStoredData', () => {
  it('counts refused data, such as only unknown keys, as something Reset clears', () => {
    expect(hasStoredData(mockEmptyBrandingSettings())).toBe(false);
    expect(hasStoredData(mockBrandingSettings())).toBe(true);
    expect(
      hasStoredData({
        ...mockEmptyBrandingSettings(),
        status: { state: 'Invalid', message: 'unknown key productname' },
      }),
    ).toBe(true);
  });
});

describe('hasAnyBrandValue and isBrandingFormDirty', () => {
  it('sees stored files as brand values', () => {
    expect(hasAnyBrandValue(values())).toBe(false);
    expect(hasAnyBrandValue(values(), mockBrandingSettings({ productName: '' }))).toBe(true);
    expect(
      hasAnyBrandValue(
        values({ removed: ['logoLight'] }),
        mockBrandingSettings({ productName: '' }),
      ),
    ).toBe(false);
  });

  it('is dirty when text, files or removes differ from the stored brand', () => {
    const stored = mockBrandingSettings();
    const initial = values({ productName: stored.productName });
    expect(isBrandingFormDirty(initial, stored)).toBe(false);
    expect(isBrandingFormDirty({ ...initial, aboutText: 'x' }, stored)).toBe(true);
    expect(isBrandingFormDirty({ ...initial, removed: ['logoLight'] }, stored)).toBe(true);
    expect(
      isBrandingFormDirty({ ...initial, files: { favicon: makeFile('f.ico', 1) } }, stored),
    ).toBe(true);
  });
});

describe('buildBrandingFormData', () => {
  it('always sends the text fields, trimmed names and LF line ends', () => {
    const formData = buildBrandingFormData(
      values({ productName: '  Acme AI  ', aboutText: 'a\r\nb' }),
    );
    expect(formData.get('productName')).toBe('Acme AI');
    expect(formData.get('portalName')).toBe('');
    expect(formData.get('aboutText')).toBe('a\nb');
    expect(formData.getAll('remove')).toEqual([]);
  });

  it('sends only changed files and removes', () => {
    const logo = makeFile('logo.svg', 10);
    const formData = buildBrandingFormData(
      values({
        productName: 'Acme',
        files: { logoLight: logo },
        removed: ['favicon', 'portalLogoDark'],
      }),
    );
    const sentLogo = formData.get('logoLight');
    expect(sentLogo).toBeInstanceOf(File);
    expect(sentLogo instanceof File ? sentLogo.name : '').toBe('logo.svg');
    expect(formData.getAll('remove')).toEqual(['favicon', 'portalLogoDark']);
    expect(formData.has('logoDark')).toBe(false);
    expect(formData.has('favicon')).toBe(false);
  });

  it('sends the new file instead of a remove for the same slot', () => {
    const formData = buildBrandingFormData(
      values({ files: { favicon: makeFile('f.ico', 1) }, removed: ['favicon'] }),
    );
    expect(formData.getAll('remove')).toEqual([]);
    expect(formData.has('favicon')).toBe(true);
  });
});

describe('parseBrandingServerError', () => {
  it('maps a slot refusal to its field and label', () => {
    expect(
      parseBrandingServerError('logoLight: the SVG is not accepted; remove scripts and try again'),
    ).toEqual({
      field: 'logoLight',
      message: 'Light logo: the SVG is not accepted; remove scripts and try again.',
    });
  });

  it('reads "is" and "must" reasons as a sentence', () => {
    expect(parseBrandingServerError('productName: is required')).toEqual({
      field: 'productName',
      message: 'Product name is required.',
    });
    expect(parseBrandingServerError('aboutText: must be 1000 characters or fewer.')).toEqual({
      field: 'aboutText',
      message: 'About text must be 1000 characters or fewer.',
    });
  });

  it('maps the total to the files', () => {
    expect(
      parseBrandingServerError('files: all files together must be at most 819200 bytes (800 KiB)'),
    ).toEqual({
      field: 'total',
      message: 'Files: all files together must be at most 819200 bytes (800 KiB).',
    });
  });

  it('keeps messages that name no form field', () => {
    expect(parseBrandingServerError('remove: names a slot that does not exist')).toEqual({
      message: 'remove: names a slot that does not exist',
    });
    expect(parseBrandingServerError('the request is larger than 1 MiB')).toEqual({
      message: 'the request is larger than 1 MiB',
    });
  });
});

describe('getBrandingFieldElementId', () => {
  it('returns the element that takes focus', () => {
    expect(getBrandingFieldElementId('productName')).toBe('branding-productName');
    expect(getBrandingFieldElementId('portalFavicon')).toBe('branding-portalFavicon-filename');
    expect(getBrandingFieldElementId('total')).toBeUndefined();
  });
});
