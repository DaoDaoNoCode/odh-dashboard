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
// 6:1, an ordinary logo shape that gets no warning.
const USUAL_LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="240" height="40"><rect width="240" height="40" fill="#06c"/></svg>';
const WIDE_LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="900" height="100"><rect width="900" height="100" fill="#06c"/></svg>';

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
        'Pages that are already open update by themselves within about 30 seconds.',
      );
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

  it('saves a name and a logo, then shows Loading and Live', () => {
    let saved = false;
    let polls = 0;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      if (!saved) {
        req.reply(mockEmptyBrandingSettings());
        return;
      }
      polls += 1;
      req.reply(
        polls === 1
          ? mockBrandingSettings({
              resourceVersion: '2',
              status: { state: 'Loading', message: '' },
            })
          : mockBrandingSettings({ resourceVersion: '2' }),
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
    brandingSettings.findLiveStatus().should('exist');
    brandingSettings.findLoadingStatus().should('not.exist');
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

  it('offers Reset when the stored data holds only keys core-bff does not know', () => {
    cy.intercept(
      { method: 'GET', pathname: BRANDING_PATH },
      {
        ...mockEmptyBrandingSettings(),
        status: { state: 'Invalid', message: 'productname: unknown key' },
      },
    );
    brandingSettings.visit();
    brandingSettings.findInvalidStatus().should('contain.text', 'productname: unknown key');
    brandingSettings.findProductNameInput().should('have.value', '');
    brandingSettings.findResetButton().should('be.enabled');
    brandingSettings
      .findSaveHint()
      .should('contain.text', 'The stored brand settings are not valid.')
      .and('not.contain.text', 'The default brand is in use');
  });

  it('stops checking after repeated Loading answers and checks again on request', () => {
    cy.clock().as('clock');
    let answer = mockBrandingSettings({ status: { state: 'Loading', message: '' } });
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(answer);
    }).as('getBranding');
    // The accessibility check in visit() needs running timers; it runs at the end instead.
    brandingSettings.visit(false);
    cy.wait('@getBranding');
    brandingSettings.findLoadingStatus().should('exist');
    for (let i = 1; i < 10; i++) {
      cy.tick(3000);
      cy.wait('@getBranding');
    }
    brandingSettings.findUnknownStatus().should('exist');
    brandingSettings.findLoadingStatus().should('not.exist');
    cy.tick(30000);
    cy.get('@getBranding.all').should('have.length', 10);

    cy.then(() => {
      answer = mockBrandingSettings();
    });
    brandingSettings.findCheckAgainButton().click();
    brandingSettings.findLiveStatus().should('exist');
    brandingSettings.findUnknownStatus().should('not.exist');
    cy.get<sinon.SinonFakeTimers>('@clock').then((clock) => clock.restore());
    cy.testA11y();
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

  it('keeps the form and retries when a status poll fails', () => {
    let saved = false;
    let polls = 0;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      if (!saved) {
        req.reply(mockBrandingSettings());
        return;
      }
      polls += 1;
      if (polls === 1) {
        req.reply({
          statusCode: 503,
          body: { error: { code: 'UNAVAILABLE', message: 'service unavailable' } },
        });
        return;
      }
      req.reply(mockBrandingSettings({ resourceVersion: '2' }));
    }).as('getBranding');
    cy.intercept({ method: 'PUT', pathname: BRANDING_PATH }, (req) => {
      saved = true;
      req.reply(
        mockBrandingSettings({ resourceVersion: '2', status: { state: 'Loading', message: '' } }),
      );
    });

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Acme AI');
    brandingSettings.findSaveButton().click();
    brandingSettings.findLoadingStatus().should('exist');

    brandingSettings
      .findRefreshFailedAlert()
      .should('contain.text', 'Could not refresh the status');
    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findLoadingStatus().should('exist');

    brandingSettings.findLiveStatus().should('exist');
    brandingSettings.findRefreshFailedAlert().should('not.exist');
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

  it('warns about wide logos', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockEmptyBrandingSettings());
    brandingSettings.visit();
    brandingSettings.uploadFile('logoDark', 'usual.svg', USUAL_LOGO_SVG);
    brandingSettings.findCurrentImage('logoDark').should('be.visible');
    brandingSettings.findWideLogoWarning('logoDark').should('not.exist');
    brandingSettings.uploadFile('logoLight', 'wide.svg', WIDE_LOGO_SVG);
    brandingSettings
      .findWideLogoWarning('logoLight')
      .should('contain.text', 'Wide logos are scaled down to fit the masthead.');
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
      );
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

  it('is read-only when the settings are managed externally', () => {
    cy.intercept(
      { method: 'GET', pathname: BRANDING_PATH },
      mockBrandingSettings({ managedExternally: true }),
    );
    brandingSettings.visit();

    brandingSettings.findManagedExternallyAlert().should('be.visible');
    brandingSettings.findProductNameInput().should('be.disabled');
    brandingSettings.findAboutTextInput().should('be.disabled');
    brandingSettings.findUploadFileButton('logoLight').should('be.disabled');
    brandingSettings.findSaveButton().should('not.exist');
    brandingSettings.findResetButton().should('not.exist');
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
