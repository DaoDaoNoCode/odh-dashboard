import {
  mockBrandingSettings,
  mockEmptyBrandingSettings,
} from '@odh-dashboard/internal/__mocks__/mockBrandingSettings';
import { mockSelfSubjectAccessReview } from '@odh-dashboard/internal/__mocks__/mockSelfSubjectAccessReview';
import { brandingSettings } from '../../../pages/brandingSettings';
import { pageNotfound } from '../../../pages/pageNotFound';
import { asProductAdminUser, asProjectAdminUser } from '../../../utils/mockUsers';
import { SelfSubjectAccessReviewModel } from '../../../utils/models';

const BRANDING_PATH = '/core-bff/api/v1/branding/default/settings';
// Narrow enough that the long portal logo error in the layout test wraps to three lines.
const NARROW_VIEWPORT_WIDTH = 360;
const LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="36"><rect width="120" height="36" fill="#06c"/></svg>';

/** Intercepts the branding page access review only; the user mock still handles every other review. */
const interceptBrandingAccess = (allowed: boolean) => {
  cy.interceptK8s('POST', SelfSubjectAccessReviewModel, (req) => {
    const { resourceAttributes } = req.body.spec;
    if (
      resourceAttributes.resource === 'auths' &&
      resourceAttributes.name === 'auth' &&
      resourceAttributes.verb === 'patch'
    ) {
      req.reply(mockSelfSubjectAccessReview({ ...resourceAttributes, allowed }));
    }
  });
};

const interceptStoredFiles = () => {
  cy.intercept(
    { method: 'GET', pathname: /^\/core-bff\/api\/v1\/branding\/default\/settings\/files\// },
    {
      headers: { 'content-type': 'image/svg+xml' },
      body: LOGO_SVG,
    },
  );
};

const bodyAsText = (body: unknown): string =>
  typeof body === 'string'
    ? body
    : body instanceof ArrayBuffer
    ? new TextDecoder().decode(body)
    : JSON.stringify(body);

describe('Branding settings', () => {
  beforeEach(() => {
    asProductAdminUser();
    interceptBrandingAccess(true);
    interceptStoredFiles();
  });

  it('shows the nav entry and the page to an administrator', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.visitWithLogin('/');
    brandingSettings.navigate();

    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findCurrentImage('logoLight').should('be.visible');
    brandingSettings
      .findLiveStatus()
      .should('contain.text', 'This dashboard serves the stored brand.')
      .and('contain.text', 'Other dashboard pods and the MaaS portal, where installed, load it')
      .and(
        'contain.text',
        'Every page shows it after a reload, including pages that are already open.',
      );
    brandingSettings.findReloadPageButton().should('not.exist');
    brandingSettings
      .findChangedInfo()
      .should('contain.text', 'Last saved on this page by admin-user');
    brandingSettings
      .findUploadFileButton('portalFavicon')
      .should('have.attr', 'aria-label', 'Upload portal tab icon');
    brandingSettings
      .findRemoveFileButton('logoLight')
      .should('have.attr', 'aria-label', 'Remove light logo');
  });

  it('saves a name and a logo, then shows Loading and Live and offers to reload the page', () => {
    let saved = false;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(
        saved ? mockBrandingSettings({ resourceVersion: '2' }) : mockEmptyBrandingSettings(),
      );
    }).as('getBranding');
    cy.intercept({ method: 'PUT', pathname: BRANDING_PATH }, (req) => {
      saved = true;
      req.reply(
        mockBrandingSettings({ resourceVersion: '2', status: { state: 'Loading', message: '' } }),
      );
    }).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findSaveButton().should('be.disabled');
    brandingSettings.findProductNameInput().type('Acme AI Cloud');
    brandingSettings.findAboutTextInput().type('Acme AI Cloud for Acme people.');
    brandingSettings.findAboutTextHelper().should('contain.text', '30 / 1000 characters');
    brandingSettings.uploadFile('logoLight', 'acme.svg', LOGO_SVG);
    brandingSettings.findCurrentImage('logoLight').should('be.visible');

    brandingSettings.findSaveButton().should('be.enabled').click();

    cy.wait('@saveBranding').then((interception) => {
      expect(interception.request.headers['if-match']).to.equal('1');
      expect(interception.request.headers['content-type']).to.contain('multipart/form-data');
      const body = bodyAsText(interception.request.body);
      expect(body).to.contain('name="productName"\r\n\r\nAcme AI Cloud\r\n');
      expect(body).to.contain('name="portalName"\r\n\r\n\r\n');
      expect(body).to.contain('name="aboutText"\r\n\r\nAcme AI Cloud for Acme people.\r\n');
      expect(body).to.contain('name="logoLight"; filename="acme.svg"');
      expect(body).to.contain(LOGO_SVG);
      expect(body).not.to.contain('name="remove"');
      expect(body).not.to.contain('name="logoDark"');
    });

    brandingSettings
      .findLoadingStatus()
      .should('contain.text', 'This dashboard has not loaded the stored brand yet.');
    brandingSettings.findCheckAgainButton().click();
    brandingSettings.findLiveStatus().should('exist');
    brandingSettings.findLoadingStatus().should('not.exist');

    // Open pages keep the brand they loaded with; the saving tab offers a reload.
    cy.window().then((win) => {
      Object.assign(win, { brandingBeforeReload: true });
    });
    brandingSettings.findReloadPageButton().should('have.text', 'Reload page').click();
    cy.window().should('not.have.property', 'brandingBeforeReload');
    brandingSettings.findLiveStatus().should('exist');
    brandingSettings.findReloadPageButton().should('not.exist');
  });

  it('shows why the stored brand is not valid', () => {
    cy.intercept(
      { method: 'GET', pathname: BRANDING_PATH },
      mockBrandingSettings({
        status: {
          state: 'Invalid',
          message:
            'logoLight: the stored file "logo-light.svg" is not accepted: it is not an accepted SVG',
        },
      }),
    ).as('getBranding');

    brandingSettings.visit();
    brandingSettings
      .findInvalidStatus()
      .should('contain.text', 'The stored brand is not valid.')
      .and('contain.text', 'This dashboard keeps serving the brand it served before.')
      .and('contain.text', 'logoLight: the stored file "logo-light.svg" is not accepted');
    brandingSettings.findLiveStatus().should('not.exist');
    brandingSettings.findLoadingStatus().should('not.exist');
  });

  it('shows the message when the account may not change the brand', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      {
        statusCode: 403,
        body: {
          error: {
            code: 'FORBIDDEN',
            message: 'your account is not allowed to change the brand settings',
          },
        },
      },
    ).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Other name');
    brandingSettings.findSaveButton().click();
    cy.wait('@saveBranding');
    brandingSettings
      .findSaveError()
      .should('contain.text', 'Saving the branding settings failed')
      .and('contain.text', 'your account is not allowed to change the brand settings');
    brandingSettings.findReloadButton().should('not.exist');
    brandingSettings.findProductNameInput().should('have.value', 'Other name');
  });

  it('keeps unsaved edits when the stored settings change elsewhere', () => {
    // Another admin's save is only served once this user has edited the form.
    let edited = false;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(
        edited
          ? mockBrandingSettings({ resourceVersion: '2', productName: 'Acme Cloud' })
          : mockBrandingSettings({ status: { state: 'Loading', message: '' } }),
      );
    });

    brandingSettings.visit();
    brandingSettings
      .findProductNameInput()
      .clear()
      .type('My edit')
      .then(() => {
        edited = true;
      });
    brandingSettings.findCheckAgainButton().click();

    brandingSettings.findChangedElsewhereAlert().should('contain.text', 'changed elsewhere');
    brandingSettings.findProductNameInput().should('have.value', 'My edit');
    brandingSettings.findLiveStatus().should('exist');

    brandingSettings.findChangedElsewhereReloadButton().click();
    brandingSettings.findProductNameInput().should('have.value', 'Acme Cloud');
    brandingSettings.findChangedElsewhereAlert().should('not.exist');
  });

  it('sends removes and If-Match for stored files', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      mockBrandingSettings({ files: {}, status: { state: 'Loading', message: '' } }),
    ).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findRemoveFileButton('logoLight').click();
    brandingSettings.findCurrentImage('logoLight').should('not.exist');
    brandingSettings.findSaveButton().click();

    cy.wait('@saveBranding').then((interception) => {
      expect(interception.request.headers['if-match']).to.equal('123456');
      const body = bodyAsText(interception.request.body);
      expect(body).to.contain('name="remove"\r\n\r\nlogoLight\r\n');
      expect(body).to.contain('name="productName"\r\n\r\nAcme AI Cloud\r\n');
    });
  });

  it('shows client-side validation errors', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    brandingSettings.visit();

    brandingSettings.findProductNameInput().clear().type('Acme <AI>');
    brandingSettings
      .findFieldError('productName')
      .should('contain.text', 'Product name cannot contain < or >.');
    brandingSettings.findSaveButton().should('be.disabled');

    brandingSettings.findProductNameInput().clear().type('Acme');
    brandingSettings.findFieldError('productName').should('not.exist');

    brandingSettings.uploadFile('favicon', 'icon.gif', 'GIF89a');
    brandingSettings
      .findFieldError('favicon')
      .should('contain.text', 'Tab icon must be a .svg, .png, .ico file.');
    brandingSettings.findCurrentImage('favicon').should('not.exist');
    brandingSettings.findRemoveFileButton('favicon').click();

    brandingSettings.findRemoveFileButton('logoLight').click();
    brandingSettings.uploadFile('logoDark', 'dark.svg', LOGO_SVG);
    brandingSettings
      .findFieldError('logoLight')
      .should('contain.text', 'Light logo is required while a dark logo is set.');
    brandingSettings.findFieldError('logoDark').should('not.exist');
    brandingSettings.findCurrentImage('logoDark').should('exist');
    brandingSettings.findSaveButton().should('be.disabled');

    brandingSettings.findCancelButton().click();
    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findCurrentImage('logoLight').scrollIntoView().should('be.visible');
    brandingSettings.findCurrentImage('logoDark').should('not.exist');
  });

  it('shows the light logo on the dark backing while no dark logo is set', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    brandingSettings.visit();

    brandingSettings.findImageBacking('logoDark').should('have.class', 'm-dark');
    brandingSettings
      .findFallbackImage('logoDark')
      .should('be.visible')
      .and('have.attr', 'src')
      .and('match', /\/files\/logoLight\b/);
    brandingSettings
      .findFallbackNote('logoDark')
      .should('contain.text', 'The light logo is used in dark theme.');
    brandingSettings.findCurrentImage('logoDark').should('not.exist');
    // No portal logo is set, so the portal dark logo field has nothing to show.
    brandingSettings.findFallbackImage('portalLogoDark').should('not.exist');
    brandingSettings.findFallbackNote('portalLogoDark').should('not.exist');

    brandingSettings.uploadFile('portalLogoLight', 'portal.svg', LOGO_SVG);
    brandingSettings
      .findFallbackImage('portalLogoDark')
      .should('have.attr', 'src')
      .and('match', /^blob:/);
    brandingSettings
      .findFallbackNote('portalLogoDark')
      .should('contain.text', 'The portal light logo is used in dark theme.');

    brandingSettings.uploadFile('logoDark', 'dark.svg', LOGO_SVG);
    brandingSettings.findCurrentImage('logoDark').should('be.visible');
    brandingSettings.findFallbackImage('logoDark').should('not.exist');
    brandingSettings.findFallbackNote('logoDark').should('not.exist');

    brandingSettings.findRemoveFileButton('logoDark').click();
    brandingSettings.findRemoveFileButton('logoLight').click();
    brandingSettings.findFallbackImage('logoDark').should('not.exist');
    brandingSettings.findImageBacking('logoDark').should('not.exist');
  });

  it('resets to the default branding after confirmation', () => {
    let reset = false;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(reset ? mockEmptyBrandingSettings() : mockBrandingSettings());
    });
    cy.intercept({ method: 'DELETE', pathname: BRANDING_PATH }, (req) => {
      reset = true;
      req.reply({ statusCode: 204 });
    }).as('resetBranding');

    brandingSettings.visit();
    brandingSettings.findResetButton().click();
    brandingSettings.findResetModal().should('be.visible');
    brandingSettings.findResetConfirmButton().click();

    cy.wait('@resetBranding').then((interception) => {
      expect(interception.request.headers['if-match']).to.equal('123456');
    });
    brandingSettings.findResetModal().should('not.exist');
    brandingSettings.findProductNameInput().should('have.value', '');
    brandingSettings.findResetButton().should('be.disabled');
    brandingSettings
      .findResetNotice()
      .should(
        'contain.text',
        'This dashboard is back to the default brand. Other dashboard pods and the MaaS portal, where installed, switch within about 5 seconds.',
      )
      .and(
        'contain.text',
        'Every page shows it after a reload, including pages that are already open.',
      );
    brandingSettings.findResetReloadPageButton().should('have.text', 'Reload page');
    brandingSettings
      .findFieldHelper('productName')
      .should(
        'contain.text',
        "Used as the browser tab title, in the About dialog and as the logo's",
      )
      .and('contain.text', `Default: ${Cypress.env('ODH_PRODUCT_NAME')}.`);
    brandingSettings.findSaveButton().should('be.disabled');
    brandingSettings
      .findSaveHint()
      .should('contain.text', 'Enter a product name or choose a file to save a brand.');

    brandingSettings.findProductNameInput().type('Acme');
    brandingSettings.findSaveHint().should('not.exist');
    brandingSettings.findFieldHelper('productName').should('not.contain.text', 'Default: ');
  });

  it('offers to reload the stored values after a conflict', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings()).as(
      'getBranding',
    );
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      {
        statusCode: 409,
        body: {
          error: {
            code: 'CONFLICT',
            message:
              'the branding settings were changed since they were loaded; reload them and try again',
          },
        },
      },
    );

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Other name');
    brandingSettings.findSaveButton().click();
    brandingSettings
      .findSaveError()
      .should('contain.text', 'the branding settings were changed since they were loaded');
    brandingSettings.findReloadButton().click();
    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findSaveError().should('not.exist');
  });

  it('shows a server refusal on the field it names and moves focus there', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      {
        statusCode: 400,
        body: {
          error: {
            code: 'BAD_REQUEST',
            message:
              'logoLight: the stored file "logo-light.svg" is not accepted: it is not an accepted SVG; upload a new one or remove it',
          },
        },
      },
    ).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Other name');
    brandingSettings.findSaveButton().click();
    cy.wait('@saveBranding');

    brandingSettings
      .findSaveError()
      .should('contain.text', 'Light logo: the stored file "logo-light.svg" is not accepted')
      .and('not.contain.text', 'logoLight:');
    brandingSettings
      .findFieldError('logoLight')
      .should('contain.text', 'Light logo: the stored file "logo-light.svg" is not accepted');
    brandingSettings.findFileNameInput('logoLight').should('be.focused');

    brandingSettings.uploadFile('logoLight', 'new.svg', LOGO_SVG);
    brandingSettings.findFieldError('logoLight').should('not.exist');
    brandingSettings.findSaveButton().should('be.enabled');
  });

  it('keeps a long field error clear of the next field at any width', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      {
        statusCode: 400,
        body: {
          error: {
            code: 'BAD_REQUEST',
            message:
              'portalLogoLight: the SVG is not accepted; logos may not contain scripts, event handlers, external references or style blocks.',
          },
        },
      },
    ).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Other name');
    brandingSettings.findSaveButton().click();
    cy.wait('@saveBranding');

    const assertErrorClearOfNextLabel = (minLines: number) => {
      brandingSettings.findFieldError('portalLogoLight').should(($error) => {
        const error = $error[0].getBoundingClientRect();
        const lineHeight = parseFloat(window.getComputedStyle($error[0]).lineHeight);
        expect(Math.round(error.height / lineHeight)).to.be.at.least(minLines);
      });
      brandingSettings.findFieldError('portalLogoLight').then(($error) => {
        brandingSettings.findFileFieldLabel('portalLogoDark').should(($label) => {
          const errorBottom = $error[0].getBoundingClientRect().bottom;
          const labelTop = $label[0].getBoundingClientRect().top;
          expect(
            labelTop - errorBottom,
            'space between the error and the next label',
          ).to.be.at.least(16);
        });
      });
    };

    brandingSettings
      .findFieldError('portalLogoLight')
      .should('contain.text', 'Portal light logo: the SVG is not accepted');
    assertErrorClearOfNextLabel(1);
    cy.viewport(NARROW_VIEWPORT_WIDTH, 1200);
    assertErrorClearOfNextLabel(3);
  });

  it('explains when the branding API is not available', () => {
    cy.intercept(
      { method: 'GET', pathname: BRANDING_PATH },
      { statusCode: 404, body: { error: { code: 'NOT_FOUND', message: 'not found' } } },
    );
    brandingSettings.visit();
    brandingSettings
      .findNotAvailable()
      .should('contain.text', 'Branding is set outside the dashboard');
  });
});

describe('Branding settings without access', () => {
  it('hides the nav entry and the page from a non-administrator', () => {
    asProjectAdminUser();
    interceptBrandingAccess(false);
    brandingSettings.visit(false);
    pageNotfound.findPage().should('exist');
    brandingSettings.findNavItem().should('not.exist');
  });
});
