import {
  mockBrandingSettings,
  mockEmptyBrandingSettings,
} from '@odh-dashboard/internal/__mocks__/mockBrandingSettings';
import { mockBrand } from '@odh-dashboard/internal/__mocks__/mockBrand';
import { mockSelfSubjectAccessReview } from '@odh-dashboard/internal/__mocks__/mockSelfSubjectAccessReview';
import { appChrome } from '../../../pages/appChrome';
import { brandingSettings } from '../../../pages/brandingSettings';
import { asProductAdminUser } from '../../../utils/mockUsers';
import { SelfSubjectAccessReviewModel } from '../../../utils/models';

const SETTINGS_PATH = '/core-bff/api/v1/branding/default/settings';
const BRAND_PATH = '/core-bff/api/v1/branding/default';
const LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="240" height="40"><rect width="240" height="40" fill="#06c"/></svg>';
// The first 16 hex characters of the SHA-256 of LOGO_SVG: pages check the bytes against ?v=.
const LOGO_VERSION = '3ea903bae8b20cfb';
const ACME = {
  appName: 'Acme AI Cloud',
  logoLight: `/branding/default/logo-light.svg?v=${LOGO_VERSION}`,
  logoDark: `/branding/default/logo-dark.svg?v=${LOGO_VERSION}`,
  favicon: `/branding/default/favicon.svg?v=${LOGO_VERSION}`,
};

// The first check runs 6 seconds after the page starts checking; allow for a slow page load.
const FIRST_CHECK_TIMEOUT = 20_000;

/** Brand files as core-bff serves them: the ETag is the hash the URL asks for. */
const interceptBrandFiles = () => {
  cy.intercept({ method: 'GET', pathname: /^\/branding\/default\// }, (req) => {
    const version = new URL(req.url).searchParams.get('v') ?? '';
    req.reply({
      headers: {
        'content-type': 'image/svg+xml',
        etag: `"${version}"`,
        'cache-control': 'public, max-age=31536000, immutable',
      },
      body: LOGO_SVG,
    });
  }).as('brandFile');
};

/** The brand read API: no brand until `branded()` says otherwise; unchanged answers are 304. */
const interceptBrandAPI = (branded: () => boolean) => {
  cy.intercept({ method: 'GET', pathname: BRAND_PATH }, (req) => {
    const etag = branded() ? '"acme"' : '"none"';
    if (req.headers['if-none-match'] === etag) {
      req.reply({ statusCode: 304, headers: { etag } });
      return;
    }
    req.reply({ headers: { etag }, body: branded() ? mockBrand({ page: ACME }) : mockBrand() });
  }).as('getBrand');
};

/** The masthead shows the brand logo for the theme in use (the run may use the dark theme). */
const findBrandLogo = () =>
  appChrome
    .findMastheadLogo()
    .should('have.attr', 'src')
    .and('be.oneOf', [ACME.logoLight, ACME.logoDark]);

/** Marks the page's window; the mark is gone after a reload. */
const markWindow = () =>
  cy.window().then((win) => {
    Object.assign(win, { liveBrandingMark: true });
  });
const windowStillMarked = () => cy.window().should('have.property', 'liveBrandingMark', true);

describe('Live brand in open pages', () => {
  beforeEach(() => {
    asProductAdminUser();
    cy.interceptK8s('POST', SelfSubjectAccessReviewModel, (req) => {
      const { resourceAttributes } = req.body.spec;
      if (resourceAttributes.resource === 'auths' && resourceAttributes.verb === 'patch') {
        req.reply(mockSelfSubjectAccessReview({ ...resourceAttributes, allowed: true }));
      }
    });
    interceptBrandFiles();
  });

  it('shows a brand saved on the Branding page in this tab without a reload', () => {
    let saved = false;
    cy.intercept({ method: 'GET', pathname: SETTINGS_PATH }, (req) => {
      req.reply(
        saved ? mockBrandingSettings({ resourceVersion: '2' }) : mockEmptyBrandingSettings(),
      );
    });
    cy.intercept({ method: 'PUT', pathname: SETTINGS_PATH }, (req) => {
      saved = true;
      req.reply(mockBrandingSettings({ resourceVersion: '2' }));
    }).as('saveBranding');
    interceptBrandAPI(() => saved);

    brandingSettings.visit();
    markWindow();
    appChrome.findMastheadLogo().should('have.attr', 'src').and('contain', '/images/');
    cy.title().should('not.eq', 'Acme AI Cloud');

    brandingSettings.findProductNameInput().type('Acme AI Cloud');
    brandingSettings.uploadFile('logoLight', 'acme.svg', LOGO_SVG);
    brandingSettings.findSaveButton().should('be.enabled').click();
    cy.wait('@saveBranding');

    findBrandLogo();
    cy.title().should('eq', 'Acme AI Cloud');
    appChrome.findFavicon().should('have.attr', 'href', ACME.favicon);
    windowStillMarked();
  });

  it('updates a page that did not save at its next check, about every 30 seconds', () => {
    let branded = false;
    interceptBrandAPI(() => branded);
    // Only the interval is faked, so the rest of the page runs as usual.
    cy.clock(Date.now(), ['setInterval']);
    cy.visitWithLogin('/');
    markWindow();
    appChrome.findMastheadLogo().should('have.attr', 'src').and('contain', '/images/');
    // The early first check, a few seconds after load, finds no brand yet.
    cy.wait('@getBrand', { timeout: FIRST_CHECK_TIMEOUT });
    appChrome.findMastheadLogo().should('have.attr', 'src').and('contain', '/images/');

    // Another admin saves; this tab learns of it at its next check.
    cy.then(() => {
      branded = true;
    });
    cy.tick(29_000);
    appChrome.findMastheadLogo().should('have.attr', 'src').and('contain', '/images/');
    cy.tick(1_000);
    cy.wait('@getBrand');
    findBrandLogo();
    cy.title().should('eq', 'Acme AI Cloud');
    appChrome.findFavicon().should('have.attr', 'href', ACME.favicon);

    // An unchanged brand at the next check is a 304 and changes nothing.
    cy.tick(30_000);
    cy.wait('@getBrand').its('response.statusCode').should('eq', 304);
    findBrandLogo();
    windowStillMarked();
  });

  it('corrects a page rendered without the latest brand at its first check, a few seconds after load', () => {
    // The replica that rendered the page had not loaded the saved brand yet; the API has it.
    interceptBrandAPI(() => true);
    cy.visitWithLogin('/');
    markWindow();
    cy.wait('@getBrand', { timeout: FIRST_CHECK_TIMEOUT });
    findBrandLogo();
    cy.title().should('eq', 'Acme AI Cloud');
    appChrome.findFavicon().should('have.attr', 'href', ACME.favicon);
    windowStillMarked();
  });
});
