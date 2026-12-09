import type { Config } from 'tailwindcss'

/**
 * Lacuna 27 do PLANO-V2: o v1 tem design system bifurcado — só `automacoes.js`
 * usa o kit, as outras telas repetem Tailwind inline com hex cravado.
 *
 * Aqui existe UMA fonte de verdade: os tokens são CSS custom properties em
 * `src/index.css` (canais HSL, sem a função `hsl()`), e o Tailwind apenas
 * deriva as cores delas. Consequências:
 *   - trocar de tema é trocar o valor da variável, não recompilar o Tailwind;
 *   - `bg-primary/10` continua funcionando por causa de `<alpha-value>`;
 *   - nenhum componente pode cravar `#4F46E5` — não há como, o token é o único
 *     caminho.
 */
const token = (name: string) => `hsl(var(--${name}) / <alpha-value>)`

export default {
  darkMode: 'class',
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        border: token('border'),
        input: token('input'),
        ring: token('ring'),
        canvas: token('canvas'),
        background: token('background'),
        foreground: token('foreground'),

        /* Índigo da marca: logotipo, favicon e login. Nunca em controle. */
        brand: {
          DEFAULT: token('brand'),
          foreground: token('brand-foreground'),
        },

        /* Fundo atrás de diálogos e gavetas — escurece nos dois temas. */
        scrim: 'hsl(var(--scrim) / var(--scrim-opacity))',

        primary: {
          DEFAULT: token('primary'),
          foreground: token('primary-foreground'),
          subtle: token('primary-subtle'),
          hover: token('primary-hover'),
        },
        secondary: {
          DEFAULT: token('secondary'),
          foreground: token('secondary-foreground'),
        },
        muted: {
          DEFAULT: token('muted'),
          foreground: token('muted-foreground'),
        },
        accent: {
          DEFAULT: token('accent'),
          foreground: token('accent-foreground'),
        },
        card: {
          DEFAULT: token('card'),
          foreground: token('card-foreground'),
        },
        popover: {
          DEFAULT: token('popover'),
          foreground: token('popover-foreground'),
        },

        /* Semânticas do produto — extraídas do kit do v1 (chunk 871). */
        success: {
          DEFAULT: token('success'),
          foreground: token('success-foreground'),
          subtle: token('success-subtle'),
        },
        warning: {
          DEFAULT: token('warning'),
          foreground: token('warning-foreground'),
          subtle: token('warning-subtle'),
        },
        destructive: {
          DEFAULT: token('destructive'),
          foreground: token('destructive-foreground'),
          subtle: token('destructive-subtle'),
        },
        /* Quem conduz a conversa: IA violeta, equipe azul. */
        ai: {
          DEFAULT: token('ai'),
          foreground: token('ai-foreground'),
          subtle: token('ai-subtle'),
        },
        equipe: {
          DEFAULT: token('equipe'),
          foreground: token('equipe-foreground'),
          subtle: token('equipe-subtle'),
        },

        /* A sidebar é escura nos dois temas — tokens próprios. */
        sidebar: {
          DEFAULT: token('sidebar'),
          foreground: token('sidebar-foreground'),
          muted: token('sidebar-muted'),
          section: token('sidebar-section'),
          border: token('sidebar-border'),
          accent: token('sidebar-accent'),
          'accent-foreground': token('sidebar-accent-foreground'),
        },
      },
      borderRadius: {
        lg: 'var(--radius)',
        md: 'calc(var(--radius) - 2px)',
        sm: 'calc(var(--radius) - 4px)',
      },
      fontFamily: {
        sans: ['var(--font-sans)'],
        mono: ['var(--font-mono)'],
      },
      /*
       * Escala tipográfica única, em rem para acompanhar o zoom do navegador.
       * Nada abaixo de 12px: o v1 chegava a 9,5px em 13 tamanhos arbitrários.
       */
      fontSize: {
        caption: ['0.75rem', { lineHeight: '1rem' }] /* 12px — metadados */,
        callout: ['0.8125rem', { lineHeight: '1.125rem' }] /* 13px — listas */,
        body: ['0.875rem', { lineHeight: '1.25rem' }] /* 14px — padrão */,
        headline: [
          '0.9375rem',
          { lineHeight: '1.25rem', fontWeight: '600' },
        ] /* 15px — título de card */,
        title: [
          '1.25rem',
          { lineHeight: '1.75rem', fontWeight: '600' },
        ] /* 20px — título da página */,
        display: [
          '1.75rem',
          { lineHeight: '2.125rem', fontWeight: '600' },
        ] /* 28px — números do painel */,
      },
      keyframes: {
        'accordion-down': {
          from: { height: '0' },
          to: { height: 'var(--radix-accordion-content-height)' },
        },
        'accordion-up': {
          from: { height: 'var(--radix-accordion-content-height)' },
          to: { height: '0' },
        },
        'fade-in': {
          from: { opacity: '0' },
          to: { opacity: '1' },
        },
        'slide-in-right': {
          from: { transform: 'translateX(100%)', opacity: '0' },
          to: { transform: 'translateX(0)', opacity: '1' },
        },
        shimmer: {
          '100%': { transform: 'translateX(100%)' },
        },
      },
      animation: {
        'accordion-down': 'accordion-down 0.2s ease-out',
        'accordion-up': 'accordion-up 0.2s ease-out',
        'fade-in': 'fade-in 0.15s ease-out',
        'slide-in-right': 'slide-in-right 0.2s ease-out',
      },
    },
  },
  plugins: [],
} satisfies Config
