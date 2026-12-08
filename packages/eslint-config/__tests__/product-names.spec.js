const { createRequire } = require('node:module');

const nativeRequire = createRequire(__filename);
const { Linter } = nativeRequire('eslint');
const tsParser = nativeRequire('@typescript-eslint/parser');
const { productNameRestrictedSyntax } = require('../product-names');

const lint = (code) => {
  const linter = new Linter();
  linter.defineParser('ts', tsParser);
  return linter.verify(
    code,
    {
      parser: 'ts',
      parserOptions: { ecmaFeatures: { jsx: true }, sourceType: 'module' },
      rules: { 'no-restricted-syntax': ['error', ...productNameRestrictedSyntax] },
    },
    { filename: 'file.tsx' },
  );
};

describe('product name restrictions', () => {
  it.each([
    ['a string literal', "const a = 'Red Hat OpenShift AI';"],
    ['a short name in any case', "const a = 'Welcome to openshift ai';"],
    ['JSX text', 'const a = <p>Open Data Hub</p>;'],
    ['a template string', 'const a = `Ask a ${role} of RHOAI`;'],
  ])('should flag %s', (_, code) => {
    expect(lint(code).map((message) => message.ruleId)).toEqual(['no-restricted-syntax']);
  });

  it.each([
    ['the vendor name', "const a = 'Not supported by Red Hat';"],
    ['OpenShift alone', "const a = 'Configure a storage class in OpenShift';"],
    ['a lower-case identifier', "const a = 'rhoai-flag';"],
    ['a longer word', "const a = 'RHOAIENG-1234';"],
    ['the build product name', 'const a = `Based on ${PRODUCT_IDENTITY_NAME}`;'],
  ])('should allow %s', (_, code) => {
    expect(lint(code)).toEqual([]);
  });
});
