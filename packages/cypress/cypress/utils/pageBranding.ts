import { mockPageBranding } from '@odh-dashboard/internal/__mocks__/mockPageBranding';

/** Markup id on the node where core-bff inlines the branding JSON. */
const BRANDING_ELEMENT_ID = 'branding-json';

/**
 * Injects into the response the same branding JSON core-bff writes into `index.html`, which lets
 * the dashboard render as a branded install. Invoke this ahead of the visit.
 */
export const interceptPageBranding = (
  branding: ReturnType<typeof mockPageBranding> = mockPageBranding(),
): void => {
  cy.intercept({ method: 'GET', pathname: '/' }, (req) => {
    req.continue((res) => {
      if (typeof res.body === 'string') {
        res.send(
          res.body.replace(
            '</title>',
            `</title><script id="${BRANDING_ELEMENT_ID}" type="application/json">${JSON.stringify(
              branding,
            )}</script>`,
          ),
        );
      }
    });
  }).as('brandedPage');
};
