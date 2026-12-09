import { mockPageBranding } from '#~/__mocks__/mockPageBranding';
import { getAboutDialogText } from '#~/app/aboutDialogText';

const rhoaiRelease = { name: 'OpenShift AI Self-Managed', version: '3.7.0' };
const odhRelease = { name: 'Open Data Hub', version: '3.4.0' };
const brand = mockPageBranding({ appName: 'Acme AI' });
const brandAboutText = 'Acme AI is our platform.\n\nAsk your administrator for access.';
const brandWithText = mockPageBranding({ appName: 'Acme AI', aboutText: brandAboutText });

describe('getAboutDialogText', () => {
  describe('without a brand', () => {
    it('should show the RHOAI paragraph and the release name', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand: undefined,
        productIdentityName: 'Red Hat OpenShift AI',
      });
      expect(text.aboutText).toMatch(/^Red Hat® OpenShift® AI/);
      expect(text.attribution).toBeUndefined();
      expect(text.version).toBe('OpenShift AI Self-Managed 3.7.0');
    });

    it('should show the ODH paragraph and the release name', () => {
      const text = getAboutDialogText({
        isRHOAI: false,
        release: odhRelease,
        brand: undefined,
        productIdentityName: 'Open Data Hub',
      });
      expect(text.aboutText).toMatch(/^Open Data Hub is an open source AI platform/);
      expect(text.attribution).toBeUndefined();
      expect(text.version).toBe('Open Data Hub 3.4.0');
    });

    it('should fall back to the default release name when the cluster reports none', () => {
      expect(
        getAboutDialogText({ isRHOAI: true, release: { version: '3.7.0' }, brand: undefined })
          .version,
      ).toBe('OpenShift AI 3.7.0');
      expect(
        getAboutDialogText({ isRHOAI: false, release: { name: '', version: '3.4.0' } }).version,
      ).toBe('Open Data Hub 3.4.0');
    });

    it('should show Unknown when the cluster reports no version', () => {
      expect(getAboutDialogText({ isRHOAI: true, release: undefined }).version).toBe('Unknown');
    });

    it('should treat a brand without a name as no brand', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand: { logoLight: '/logo.svg' },
      });
      expect(text.aboutText).toBeDefined();
      expect(text.attribution).toBeUndefined();
    });

    it('should ignore an About text when the brand has no name', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand: { aboutText: brandAboutText },
      });
      expect(text.aboutText).toMatch(/^Red Hat® OpenShift® AI/);
    });
  });

  describe('with a brand', () => {
    it('should replace the paragraph with a line naming the build product, never the brand', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand,
        productIdentityName: 'Red Hat OpenShift AI',
      });
      expect(text.aboutText).toBeUndefined();
      expect(text.attribution).toBe('Based on Red Hat OpenShift AI');
      expect(text.version).toBe('OpenShift AI Self-Managed 3.7.0');
    });

    it("should show the brand's About text above the attribution line", () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand: brandWithText,
        productIdentityName: 'Red Hat OpenShift AI',
      });
      expect(text).toEqual({
        aboutText: brandAboutText,
        attribution: 'Based on Red Hat OpenShift AI',
        version: 'OpenShift AI Self-Managed 3.7.0',
      });
    });

    it('should treat a blank brand About text as none', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand: { appName: 'Acme AI', aboutText: '  \n ' },
        productIdentityName: 'Red Hat OpenShift AI',
      });
      expect(text).not.toHaveProperty('aboutText');
      expect(text.attribution).toBe('Based on Red Hat OpenShift AI');
    });

    it('should drop the attribution when the build has no product name', () => {
      const text = getAboutDialogText({
        isRHOAI: true,
        release: rhoaiRelease,
        brand,
        productIdentityName: '',
      });
      expect(text.attribution).toBeUndefined();
      expect(text.version).toBe('OpenShift AI Self-Managed 3.7.0');
    });
  });
});
