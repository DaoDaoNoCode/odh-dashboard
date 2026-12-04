import {
  mockBrandingSettings,
  mockEmptyBrandingSettings,
} from '@odh-dashboard/internal/__mocks__/mockBrandingSettings';
import { mockSelfSubjectAccessReview } from '@odh-dashboard/internal/__mocks__/mockSelfSubjectAccessReview';
import { brandingSettings } from '../../../pages/brandingSettings';
import { pageNotfound } from '../../../pages/pageNotFound';
import { asProductAdminUser, asProjectAdminUser } from '../../../utils/mockUsers';
import { SelfSubjectAccessReviewModel } from '../../../utils/models';

const BRANDING_PATH = '/core-bff/api/v1/branding';
const LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="36"><rect width="120" height="36" fill="#06c"/></svg>';
const WIDE_LOGO_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="100"><rect width="600" height="100" fill="#06c"/></svg>';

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
    { method: 'GET', pathname: /^\/core-bff\/api\/v1\/branding\/files\// },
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
    brandingSettings.findAppliedStatus().should('exist');
    brandingSettings.findChangedInfo().should('contain.text', 'admin-user');
    brandingSettings.findPreviewTabTitle().should('have.text', 'Acme AI Cloud');
  });

  it('saves a name and a logo, then shows Pending and Applied', () => {
    let saved = false;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(
        saved ? mockBrandingSettings({ resourceVersion: '2' }) : mockEmptyBrandingSettings(),
      );
    }).as('getBranding');
    cy.intercept({ method: 'PUT', pathname: BRANDING_PATH }, (req) => {
      saved = true;
      req.reply(
        mockBrandingSettings({ resourceVersion: '2', status: { state: 'Pending', message: '' } }),
      );
    }).as('saveBranding');

    brandingSettings.visit();
    brandingSettings.findSaveButton().should('be.disabled');
    brandingSettings.findProductNameInput().type('Acme AI Cloud');
    brandingSettings.findAboutTextInput().type('Acme AI Cloud for Acme people.');
    brandingSettings.findAboutTextHelper().should('contain.text', '30 / 1000 characters');
    brandingSettings.uploadFile('logoLight', 'acme.svg', LOGO_SVG);
    brandingSettings.findCurrentImage('logoLight').should('be.visible');
    brandingSettings.findPreviewTabTitle().should('have.text', 'Acme AI Cloud');
    brandingSettings.findPreviewAboutName().should('have.text', 'Acme AI Cloud');
    brandingSettings
      .findPreviewMastheadImage('dark')
      .should('have.attr', 'src')
      .and('match', /^blob:/);

    brandingSettings.findSaveButton().should('be.enabled').click();

    cy.wait('@saveBranding').then((interception) => {
      expect(interception.request.headers).not.to.have.property('if-match');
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
      .findPendingStatus()
      .should('contain.text', 'Saved. The dashboard restarts to apply the brand');
    brandingSettings.findAppliedStatus().should('exist');
    brandingSettings.findPendingStatus().should('not.exist');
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
        mockBrandingSettings({ resourceVersion: '2', status: { state: 'Pending', message: '' } }),
      );
    });

    brandingSettings.visit();
    brandingSettings.findProductNameInput().clear().type('Acme AI');
    brandingSettings.findSaveButton().click();
    brandingSettings.findPendingStatus().should('exist');

    brandingSettings
      .findRefreshFailedAlert()
      .should('contain.text', 'Could not refresh the status');
    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findPendingStatus().should('exist');

    brandingSettings.findAppliedStatus().should('exist');
    brandingSettings.findRefreshFailedAlert().should('not.exist');
  });

  it('keeps unsaved edits when the stored settings change elsewhere', () => {
    // Another admin's save is only served once this user has edited the form.
    let edited = false;
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, (req) => {
      req.reply(
        edited
          ? mockBrandingSettings({ resourceVersion: '2', productName: 'Acme Cloud' })
          : mockBrandingSettings({ status: { state: 'Pending', message: '' } }),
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
    brandingSettings.findAppliedStatus().should('exist');

    brandingSettings.findChangedElsewhereReloadButton().click();
    brandingSettings.findProductNameInput().should('have.value', 'Acme Cloud');
    brandingSettings.findChangedElsewhereAlert().should('not.exist');
  });

  it('sends removes and If-Match for stored files', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockBrandingSettings());
    cy.intercept(
      { method: 'PUT', pathname: BRANDING_PATH },
      mockBrandingSettings({ files: {}, status: { state: 'Pending', message: '' } }),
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
    brandingSettings.findRemoveFileButton('favicon').click();

    brandingSettings.findRemoveFileButton('logoLight').click();
    brandingSettings.uploadFile('logoDark', 'dark.svg', LOGO_SVG);
    brandingSettings
      .findFieldError('logoDark')
      .should('contain.text', 'Dark logo requires a light logo.');
    brandingSettings.findSaveButton().should('be.disabled');

    brandingSettings.findCancelButton().click();
    brandingSettings.findProductNameInput().should('have.value', 'Acme AI Cloud');
    brandingSettings.findCurrentImage('logoLight').scrollIntoView().should('be.visible');
    brandingSettings.findCurrentImage('logoDark').should('not.exist');
  });

  it('warns about wide logos', () => {
    cy.intercept({ method: 'GET', pathname: BRANDING_PATH }, mockEmptyBrandingSettings());
    brandingSettings.visit();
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

  it('is read-only when the settings are managed externally', () => {
    cy.intercept(
      { method: 'GET', pathname: BRANDING_PATH },
      mockBrandingSettings({ managedExternally: true }),
    );
    brandingSettings.visit();

    brandingSettings.findManagedExternallyAlert().should('be.visible');
    brandingSettings.findProductNameInput().should('be.disabled');
    brandingSettings.findAboutTextInput().should('be.disabled');
    brandingSettings
      .findFileField('logoLight')
      .findByRole('button', { name: 'Upload' })
      .should('be.disabled');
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
