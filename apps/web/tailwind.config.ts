import type { Config } from 'tailwindcss';

/**
 * EntityFlow design tokens (issue #42) — carried verbatim from the Stitch
 * export (`entityflow_enterprise_ai_crm/entityflow_design_system.md`):
 * achromatic high-contrast monochrome, semantic status colors reserved for
 * record states, the 8px spatial grid, the Inter type scale with tabular
 * numerals in the UI layer, restrained radii and the mechanical motion set.
 */
const config: Config = {
  darkMode: 'class',
  content: ['./app/**/*.{ts,tsx}', './components/**/*.{ts,tsx}', './lib/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        success: '#15803D',
        'on-success': '#FFFFFF',
        'success-container': '#DCFCE7',
        'on-success-container': '#14532D',
        warning: '#A16207',
        'on-warning': '#FFFFFF',
        'warning-container': '#FEF9C3',
        'on-warning-container': '#713F12',
        error: '#B91C1C',
        'on-error': '#FFFFFF',
        'error-container': '#FEE2E2',
        'on-error-container': '#7F1D1D',
        'light-background': '#FAFAFA',
        'light-on-background': '#111111',
        'light-surface': '#FFFFFF',
        'light-on-surface': '#111111',
        'light-surface-container': '#F5F5F5',
        'light-on-surface-container': '#111111',
        'light-on-surface-variant': '#666666',
        'light-outline': '#E5E5E5',
        'light-primary': '#000000',
        'light-on-primary': '#FFFFFF',
        'light-secondary': '#F5F5F5',
        'light-on-secondary': '#111111',
        'dark-background': '#0A0A0A',
        'dark-on-background': '#EDEDED',
        'dark-surface': '#171717',
        'dark-on-surface': '#EDEDED',
        'dark-surface-container': '#1F1F1F',
        'dark-on-surface-container': '#EDEDED',
        'dark-on-surface-variant': '#A3A3A3',
        'dark-outline': '#262626',
        'dark-primary': '#FFFFFF',
        'dark-on-primary': '#000000',
        'dark-secondary': '#262626',
        'dark-on-secondary': '#EDEDED',
      },
      spacing: {
        xs: '4px',
        sm: '8px',
        md: '16px',
        lg: '24px',
        xl: '32px',
        '2xl': '48px',
      },
      fontFamily: {
        display: ['var(--font-inter)', 'Inter', 'sans-serif'],
        headline: ['var(--font-inter)', 'Inter', 'sans-serif'],
        title: ['var(--font-inter)', 'Inter', 'sans-serif'],
        body: ['var(--font-inter)', 'Inter', 'sans-serif'],
        label: ['var(--font-inter)', 'Inter', 'sans-serif'],
      },
      fontSize: {
        'display-lg': [
          '40px',
          { lineHeight: '48px', letterSpacing: '-0.025em', fontWeight: '600' },
        ],
        'display-lg-mobile': [
          '32px',
          { lineHeight: '38px', letterSpacing: '-0.02em', fontWeight: '600' },
        ],
        'headline-lg': [
          '24px',
          { lineHeight: '32px', letterSpacing: '-0.02em', fontWeight: '600' },
        ],
        'headline-md': [
          '18px',
          { lineHeight: '24px', letterSpacing: '-0.015em', fontWeight: '600' },
        ],
        'title-md': ['16px', { lineHeight: '24px', letterSpacing: '-0.01em', fontWeight: '500' }],
        'body-md': ['14px', { lineHeight: '20px', letterSpacing: '0em', fontWeight: '400' }],
        'body-sm': ['13px', { lineHeight: '18px', letterSpacing: '0em', fontWeight: '400' }],
        'label-lg': ['14px', { lineHeight: '20px', letterSpacing: '0em', fontWeight: '500' }],
        'label-md': ['12px', { lineHeight: '16px', letterSpacing: '0.01em', fontWeight: '500' }],
        'label-sm': ['11px', { lineHeight: '16px', letterSpacing: '0.02em', fontWeight: '500' }],
      },
      borderRadius: {
        sm: '6px',
        DEFAULT: '8px',
        md: '8px',
        full: '9999px',
      },
      transitionDuration: {
        'state-change': '120ms',
        'surface-enter': '200ms',
        'surface-exit': '150ms',
      },
      transitionTimingFunction: {
        'state-change': 'ease-out',
        'surface-enter': 'cubic-bezier(0.2, 0, 0, 1)',
        'surface-exit': 'cubic-bezier(0.3, 0, 1, 1)',
      },
    },
  },
  plugins: [],
};

export default config;
