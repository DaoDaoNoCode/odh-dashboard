import { appChrome } from './appChrome';

class BrandingSettings {
  visit(wait = true) {
    cy.visitWithLogin('/settings/branding');
    if (wait) {
      this.wait();
    }
  }

  private wait() {
    cy.findByTestId('app-page-title').should('have.text', 'Branding');
    cy.testA11y();
  }

  navigate() {
    this.findNavItem().click();
    this.wait();
  }

  findNavItem() {
    return appChrome.findNavItem({ name: 'Branding', rootSection: 'Settings' });
  }

  findProductNameInput() {
    return cy.findByTestId('branding-productName');
  }

  findPortalNameInput() {
    return cy.findByTestId('branding-portalName');
  }

  findAboutTextInput() {
    return cy.findByTestId('branding-aboutText');
  }

  findAboutTextHelper() {
    return cy.findByTestId('branding-aboutText-helper');
  }

  findFileField(slot: string) {
    return cy.findByTestId(`branding-file-${slot}`);
  }

  uploadFile(slot: string, fileName: string, contents: string) {
    this.findFileField(slot)
      .find('input[type="file"]')
      .selectFile(
        { contents: Cypress.Buffer.from(contents), fileName },
        { force: true, action: 'drag-drop' },
      );
  }

  findRemoveFileButton(slot: string) {
    return this.findFileField(slot).findByRole('button', { name: 'Remove' });
  }

  findCurrentImage(slot: string) {
    return cy.findByTestId(`branding-current-${slot}`);
  }

  findFieldError(field: string) {
    return cy.findByTestId(`branding-error-${field}`);
  }

  findSaveButton() {
    return cy.findByTestId('branding-save');
  }

  findCancelButton() {
    return cy.findByTestId('branding-cancel');
  }

  findResetButton() {
    return cy.findByTestId('branding-reset');
  }

  findResetModal() {
    return cy.findByTestId('branding-reset-modal');
  }

  findResetConfirmButton() {
    return cy.findByTestId('branding-reset-confirm');
  }

  findPendingStatus() {
    return cy.findByTestId('branding-status-pending');
  }

  findAppliedStatus() {
    return cy.findByTestId('branding-status-applied');
  }

  findInvalidStatus() {
    return cy.findByTestId('branding-status-invalid');
  }

  findChangedInfo() {
    return cy.findByTestId('branding-changed');
  }

  findManagedExternallyAlert() {
    return cy.findByTestId('branding-managed-externally');
  }

  findSaveError() {
    return cy.findByTestId('branding-save-error');
  }

  findReloadButton() {
    return cy.findByTestId('branding-reload');
  }

  findNotAvailable() {
    return cy.findByTestId('branding-not-available');
  }

  findPreviewTabTitle() {
    return cy.findByTestId('branding-preview-tab-title');
  }

  findPreviewAboutName() {
    return cy.findByTestId('branding-preview-about-name');
  }

  findPreviewMasthead(theme: 'light' | 'dark') {
    return cy.findByTestId(`branding-preview-masthead-${theme}`);
  }

  findPreviewMastheadImage(theme: 'light' | 'dark') {
    return this.findPreviewMasthead(theme).findByRole('img');
  }

  findWideLogoWarning(slot: string) {
    return cy.findByTestId(`branding-wide-warning-${slot}`);
  }

  findRefreshFailedAlert() {
    return cy.findByTestId('branding-refresh-failed');
  }

  findChangedElsewhereAlert() {
    return cy.findByTestId('branding-changed-elsewhere');
  }

  findChangedElsewhereReloadButton() {
    return cy.findByTestId('branding-changed-elsewhere-reload');
  }
}

export const brandingSettings = new BrandingSettings();
