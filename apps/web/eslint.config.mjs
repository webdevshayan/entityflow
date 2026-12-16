import tsPlugin from '@typescript-eslint/eslint-plugin';
import tsParser from '@typescript-eslint/parser';
import reactPlugin from 'eslint-plugin-react';
import reactHooksPlugin from 'eslint-plugin-react-hooks';
import nextPlugin from '@next/eslint-plugin-next';
import prettierConfig from 'eslint-config-prettier';

// eslint:recommended, eslint 8.57.1 set, extracted verbatim from
// `eslint --print-config` at migration time (2026-12-17). Inlined as data
// because eslint v10 (dependabot #74) no longer depends on @eslint/js, so a
// require('@eslint/js') import would break the gate after the bumps land.
// Stylistic entries here (no-extra-semi and friends) are disabled again by
// eslint-config-prettier below, exactly as in the eslintrc chain.
const eslintRecommended = {
  'constructor-super': 'error',
  'for-direction': 'error',
  'getter-return': 'error',
  'no-async-promise-executor': 'error',
  'no-case-declarations': 'error',
  'no-class-assign': 'error',
  'no-compare-neg-zero': 'error',
  'no-cond-assign': 'error',
  'no-const-assign': 'error',
  'no-constant-condition': 'error',
  'no-control-regex': 'error',
  'no-debugger': 'error',
  'no-delete-var': 'error',
  'no-dupe-args': 'error',
  'no-dupe-class-members': 'error',
  'no-dupe-else-if': 'error',
  'no-dupe-keys': 'error',
  'no-duplicate-case': 'error',
  'no-empty': 'error',
  'no-empty-character-class': 'error',
  'no-empty-pattern': 'error',
  'no-ex-assign': 'error',
  'no-extra-boolean-cast': 'error',
  'no-extra-semi': 'error',
  'no-fallthrough': 'error',
  'no-func-assign': 'error',
  'no-global-assign': 'error',
  'no-import-assign': 'error',
  'no-inner-declarations': 'error',
  'no-invalid-regexp': 'error',
  'no-irregular-whitespace': 'error',
  'no-loss-of-precision': 'error',
  'no-misleading-character-class': 'error',
  'no-mixed-spaces-and-tabs': 'error',
  'no-new-symbol': 'error',
  'no-nonoctal-decimal-escape': 'error',
  'no-obj-calls': 'error',
  'no-octal': 'error',
  'no-prototype-builtins': 'error',
  'no-redeclare': 'error',
  'no-regex-spaces': 'error',
  'no-self-assign': 'error',
  'no-setter-return': 'error',
  'no-shadow-restricted-names': 'error',
  'no-sparse-arrays': 'error',
  'no-this-before-super': 'error',
  'no-undef': 'error',
  'no-unexpected-multiline': 'error',
  'no-unreachable': 'error',
  'no-unsafe-finally': 'error',
  'no-unsafe-negation': 'error',
  'no-unsafe-optional-chaining': 'error',
  'no-unused-labels': 'error',
  'no-unused-vars': 'error',
  'no-useless-backreference': 'error',
  'no-useless-catch': 'error',
  'no-useless-escape': 'error',
  'no-with': 'error',
  'require-yield': 'error',
  'use-isnan': 'error',
  'valid-typeof': 'error',
};

// typescript-eslint's eslint-recommended bookkeeping, measured at migration
// time (plugin 7.16.0): rules TypeScript itself enforces are turned off for
// TS files; the four style rules keep their eslintrc-chain severities.
const tsHandledRules = {
  'constructor-super': 'off',
  'getter-return': 'off',
  'no-const-assign': 'off',
  'no-dupe-args': 'off',
  'no-dupe-class-members': 'off',
  'no-dupe-keys': 'off',
  'no-func-assign': 'off',
  'no-import-assign': 'off',
  'no-new-symbol': 'off',
  'no-new-native-nonconstructor': 'off',
  'no-obj-calls': 'off',
  'no-redeclare': 'off',
  'no-setter-return': 'off',
  'no-this-before-super': 'off',
  'no-undef': 'off',
  'no-unreachable': 'off',
  'no-unsafe-negation': 'off',
  'no-var': 'error',
  'prefer-const': 'error',
  'prefer-rest-params': 'error',
  'prefer-spread': 'error',
};

// @typescript-eslint/recommended, plugin 7.16.0 set, extracted verbatim from
// `eslint --print-config` at migration time (2026-12-17). Inlined as data so
// the effective rule set is byte-stable when dependabot #74/#75 jump the
// plugin to v8 (its recommended set adds rules this repo has not reviewed).
const tsRecommendedRules = {
  '@typescript-eslint/ban-ts-comment': 'error',
  '@typescript-eslint/ban-types': 'error',
  'no-array-constructor': 'off',
  '@typescript-eslint/no-array-constructor': 'error',
  '@typescript-eslint/no-duplicate-enum-values': 'error',
  '@typescript-eslint/no-explicit-any': 'error',
  '@typescript-eslint/no-extra-non-null-assertion': 'error',
  'no-loss-of-precision': 'off',
  '@typescript-eslint/no-loss-of-precision': 'error',
  '@typescript-eslint/no-misused-new': 'error',
  '@typescript-eslint/no-namespace': 'error',
  '@typescript-eslint/no-non-null-asserted-optional-chain': 'error',
  '@typescript-eslint/no-this-alias': 'error',
  '@typescript-eslint/no-unnecessary-type-constraint': 'error',
  '@typescript-eslint/no-unsafe-declaration-merging': 'error',
  'no-unused-vars': 'off',
  '@typescript-eslint/no-unused-vars': 'error',
  '@typescript-eslint/no-var-requires': 'error',
  '@typescript-eslint/prefer-as-const': 'error',
  '@typescript-eslint/triple-slash-reference': 'error',
};

// Availability guard (measured need, see PR evidence): upstream majors remove
// rules this set names (ts-eslint v8 dropped @typescript-eslint/ban-types and
// @typescript-eslint/no-var-requires; eslint v10 drops deprecated core
// rules). A missing rule hard-errors the whole flat-config run, so entries
// the installed toolchain no longer ships are dropped at load time. The
// removed-rule names per version are recorded in the migration PR body.
import * as eslintApi from 'eslint';
import * as eslintUnsupported from 'eslint/use-at-your-own-risk';
// Core-rule registry acquisition must survive the eslint 8 -> 10 major jump:
// v9+ moved the registry to the unsupported-API export (builtinRules) and
// dropped Linter#getRules(); v8.57 ships both. See sim evidence in the PR body.
const coreRuleNames = (() => {
  const builtin = eslintUnsupported.builtinRules;
  if (builtin && typeof builtin.has === 'function') return builtin;
  try {
    const LinterCtor = eslintApi.Linter ?? eslintApi.default?.Linter;
    if (typeof LinterCtor === 'function') {
      const rules = new LinterCtor().getRules();
      if (rules && typeof rules.has === 'function') return rules;
    }
  } catch {
    // fall through to fail-open
  }
  return null;
})();
const keepKnownRules = (ruleSet, pluginRules) => {
  const kept = { ...ruleSet };
  for (const name of Object.keys(kept)) {
    if (name.startsWith('@typescript-eslint/')) {
      if (!pluginRules[name.slice('@typescript-eslint/'.length)]) delete kept[name];
    } else if (!coreRuleNames.has(name)) {
      delete kept[name];
    }
  }
  return kept;
};

const commonRules = keepKnownRules(tsRecommendedRules, tsPlugin.rules);

const common = {
  languageOptions: {
    ecmaVersion: 'latest',
    sourceType: 'module',
    parser: tsParser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
  settings: { react: { version: 'detect' } },
  linterOptions: { reportUnusedDisableDirectives: 'off' },
  plugins: {
    '@typescript-eslint': tsPlugin,
    react: reactPlugin,
    'react-hooks': reactHooksPlugin,
    '@next/next': nextPlugin,
  },
  rules: {
    ...eslintRecommended,
    // @typescript-eslint/recommended (inlined, byte-stable across plugin v8)
    ...commonRules,
    // react/recommended in flat form (shipped by eslint-plugin-react 7.35+)
    ...reactPlugin.configs.flat.recommended.rules,
    // react-hooks/recommended
    ...reactHooksPlugin.configs.recommended.rules,
    // @next/next/recommended in flat form (plugin 15+ ships it; the eslintrc
    // chain used recommended-legacy, same rule set)
    ...nextPlugin.configs.recommended.rules,
    // eslint-config-prettier: disables the stylistic rules prettier owns
    ...prettierConfig.rules,
    // custom rules ported verbatim from the old .eslintrc.cjs
    '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_' }],
    '@typescript-eslint/explicit-module-boundary-types': 'off',
    'react/react-in-jsx-scope': 'off',
    'no-console': ['warn', { allow: ['warn', 'error'] }],
    eqeqeq: ['error', 'always'],
  },
};

const tsFiles = {
  files: ['**/*.ts', '**/*.tsx', '**/*.mts', '**/*.cts'],
  rules: tsHandledRules,
};

// Plain-JS config files (next.config.mjs, postcss.config.mjs) still get
// no-undef from eslint:recommended, so they need the globals the old
// `env: { browser: true, node: true }` block used to inject. TS files keep
// no-undef off via tsHandledRules, so they need none of these. The set is
// the measured minimum plus the standard node entry points.
const jsGlobals = {
  files: ['**/*.js', '**/*.mjs', '**/*.cjs'],
  languageOptions: {
    globals: {
      process: 'readonly',
      console: 'readonly',
      Buffer: 'readonly',
      global: 'readonly',
      require: 'readonly',
      module: 'readonly',
      __dirname: 'readonly',
      __filename: 'readonly',
      URL: 'readonly',
      URLSearchParams: 'readonly',
      setTimeout: 'readonly',
      clearTimeout: 'readonly',
      setInterval: 'readonly',
      clearInterval: 'readonly',
      queueMicrotask: 'readonly',
      structuredClone: 'readonly',
      performance: 'readonly',
      fetch: 'readonly',
      AbortController: 'readonly',
      TextDecoder: 'readonly',
      TextEncoder: 'readonly',
    },
  },
};

export default [
  {
    ignores: [
      'node_modules/',
      'dist/',
      '.next/',
      'coverage/',
      'package-lock.json',
      'next-env.d.ts',
    ],
  },
  common,
  tsFiles,
  jsGlobals,
];
