import js from '@eslint/js'
import prettier from 'eslint-config-prettier'
import reactHooks from 'eslint-plugin-react-hooks'
import reactRefresh from 'eslint-plugin-react-refresh'
import globals from 'globals'
import tseslint from 'typescript-eslint'

export default tseslint.config(
  {
    // Código gerado pelo orval não é revisado à mão.
    ignores: ['dist', 'coverage', 'src/api/gen', 'node_modules'],
  },
  js.configs.recommended,
  tseslint.configs.recommended,
  {
    files: ['**/*.{ts,tsx}'],
    languageOptions: {
      ecmaVersion: 2023,
      globals: globals.browser,
    },
    plugins: {
      'react-hooks': reactHooks,
      'react-refresh': reactRefresh,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'react-refresh/only-export-components': [
        'warn',
        { allowConstantExport: true },
      ],
      '@typescript-eslint/consistent-type-imports': [
        'error',
        { prefer: 'type-imports', fixStyle: 'inline-type-imports' },
      ],
      '@typescript-eslint/no-unused-vars': [
        'error',
        { argsIgnorePattern: '^_', varsIgnorePattern: '^_' },
      ],
      // Lacuna 31 do PLANO-V2: nada de string de UI cravada no JSX — tudo passa
      // pelo i18n. A regra abaixo não cobre isso sozinha, mas o code review sim.
      'no-restricted-syntax': [
        'error',
        {
          selector: "CallExpression[callee.name='confirm']",
          message: 'Use o Dialog de confirmação (lacuna 15), não confirm().',
        },
        {
          selector: "CallExpression[callee.name='prompt']",
          message: 'Use um Dialog com formulário (lacuna 15), não prompt().',
        },
      ],
    },
  },
  {
    /*
     * Rotas e primitivos de UI exportam, por desenho, coisas que não são
     * componentes: a definição da rota (`createRoute`), os schemas de search e
     * as variantes do CVA. Fast Refresh degrada para reload nesses arquivos, o
     * que é aceitável — a alternativa seria espalhar cada rota por dois
     * arquivos sem ganho nenhum.
     */
    files: [
      'src/routes/**/*.tsx',
      'src/components/ui/**/*.tsx',
      'src/lib/theme.tsx',
    ],
    rules: {
      'react-refresh/only-export-components': 'off',
    },
  },
  {
    files: ['**/*.{js,mjs,cjs}', 'scripts/**/*'],
    ignores: ['public/sw.js'],
    languageOptions: { globals: globals.node },
  },
  {
    // O service worker roda no escopo do worker, não no Node nem na janela:
    // `self` e `caches` são globais de lá.
    files: ['public/sw.js'],
    languageOptions: { globals: globals.serviceworker },
  },
  {
    files: ['vite.config.ts', 'orval.config.ts', 'tailwind.config.ts'],
    languageOptions: { globals: globals.node },
  },
  prettier,
)
