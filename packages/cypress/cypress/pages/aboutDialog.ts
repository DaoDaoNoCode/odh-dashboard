import { appChrome } from './appChrome';
import { TableRow } from './components/table';
import Chainable = Cypress.Chainable;

export class AboutDialog {
  show(wait = true): void {
    appChrome.findHelpButton().click();
    cy.findByTestId('help-about-item').click();
    if (wait) {
      this.wait();
    }
  }

  private wait() {
    cy.findByTestId('home-page').should('be.visible');
    cy.testA11y();
  }

  findText(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-text');
  }

  findImageByAltText(altText: string): Chainable<JQuery<HTMLElement>> {
    return cy.get(`img[alt*="${altText}"]`);
  }

  findAttribution(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-attribution');
  }

  findProductVersionLabel(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-product-name');
  }

  findProductVersion(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-version');
  }

  findChannel(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-channel');
  }

  findAccessLevel(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-access-level');
  }

  findLastUpdate(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('about-last-update');
  }

  findTable(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('component-releases-table');
  }

  findComponentsHeading(): Chainable<JQuery<HTMLElement>> {
    return cy.findByTestId('odh-about-dialog').findByRole('heading', { name: 'Components' });
  }

  findTableColumnHeader(name: string): Chainable<JQuery<HTMLElement>> {
    return this.findTable().findByRole('columnheader', { name });
  }

  getComponentReleasesRow(name: string): TableRow {
    return new TableRow(() =>
      this.findTable().findAllByTestId('table-row-data').contains(name).parents('tr'),
    );
  }

  getComponentReleasesText(name: string): Cypress.Chainable<string[]> {
    return this.findTable().then<string[]>(($table) => {
      const rows = Array.from($table[0].querySelectorAll<HTMLTableRowElement>('tbody > tr'));
      const componentName = name.trim().toLowerCase();
      let rowIndex = 0;

      while (rowIndex < rows.length) {
        const componentCell = rows[rowIndex].cells.item(0);
        const rowSpan = componentCell?.rowSpan || 1;
        // The component name appears only on the first row of its group.
        if (componentCell?.innerText.trim().toLowerCase() === componentName) {
          return rows
            .slice(rowIndex, rowIndex + rowSpan)
            .flatMap((row) => Array.from(row.cells, (cell) => cell.innerText));
        }
        rowIndex += rowSpan;
      }
      return [];
    });
  }

  isAdminAccessLevel(): Chainable<JQuery<HTMLElement>> {
    return this.findAccessLevel().should('contain.text', 'Administrator');
  }

  isUserAccessLevel(): Chainable<JQuery<HTMLElement>> {
    return this.findAccessLevel().should('contain.text', 'Non-administrator');
  }
}

export const aboutDialog = new AboutDialog();
