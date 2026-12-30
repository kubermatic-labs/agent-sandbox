// The UI kit's check that the frontend hard-codes no colours (desktop spec 2.4). It is a package of its own because
// typescript-eslint does not support the frontend's TypeScript version yet.
import kubermatic from '@kubermatic/eslint-config/rules';
import tseslint from 'typescript-eslint';

export default [
  {
    files: ['**/*.{ts,tsx}'],
    ignores: ['**/*.test.{ts,tsx}'],
    languageOptions: { parser: tseslint.parser },
    // Some comments are for rules that are not checked here.
    linterOptions: { reportUnusedDisableDirectives: 'off' },
    plugins: { kubermatic },
    rules: { 'kubermatic/no-color-literals': 'error' },
  },
];
