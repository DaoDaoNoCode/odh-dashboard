// `no-restricted-syntax` selectors meant to strip product names from user-facing text.
// Referenced from `typescript.js` and from frontend packages that do not inherit that base.

const message = (name) =>
  `Do not hard code the product name \`${name}\`. Use \`getDisplayProductName()\` from \`@odh-dashboard/ui-core/utilities/branding\` or neutral wording instead.`;

const selectorsFor = (pattern) =>
  [
    `Literal[value=${pattern}]`,
    `JSXText[value=${pattern}]`,
    `TemplateElement[value.raw=${pattern}]`,
  ].join(',');

/** A hit on "OpenShift AI" matches the longer "Red Hat OpenShift AI" form as well. */
const productNameRestrictedSyntax = [
  {
    selector: selectorsFor('/\\bOpenShift AI\\b/i'),
    message: message('OpenShift AI'),
  },
  {
    selector: selectorsFor('/\\bRHOAI\\b/'),
    message: message('RHOAI'),
  },
  {
    selector: selectorsFor('/\\bOpen Data Hub\\b/i'),
    message: message('Open Data Hub'),
  },
];

/** Globs that may contain product names—test files, mocks, Cypress, and upstream folders. */
const productNameExcludedFiles = [
  '**/__mocks__/**',
  '**/__tests__/**',
  '**/cypress/**',
  '**/upstream/**',
  '**/*.spec.ts',
  '**/*.spec.tsx',
  '**/*.test.ts',
  '**/*.test.tsx',
  '**/*.cy.ts',
];

module.exports = { productNameRestrictedSyntax, productNameExcludedFiles };
