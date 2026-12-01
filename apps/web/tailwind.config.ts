import type { Config } from 'tailwindcss';

/**
 * Lumina design tokens.
 * - `brand`: indigo → violet scale used for primary actions, active states, focus and selection.
 * - `canvas` / `surface`: neutral page and card backgrounds for light and dark themes.
 * Component classes built on these live in src/app/globals.css (`@layer components`).
 */
const config: Config = {
  darkMode: 'class',
  content: [
    './src/pages/**/*.{js,ts,jsx,tsx,mdx}',
    './src/components/**/*.{js,ts,jsx,tsx,mdx}',
    './src/app/**/*.{js,ts,jsx,tsx,mdx}',
    './src/context/**/*.{js,ts,jsx,tsx,mdx}',
  ],
  theme: {
    extend: {
      fontFamily: {
        sans: ['Inter', '-apple-system', 'BlinkMacSystemFont', '"PingFang SC"', '"Noto Sans SC"', 'sans-serif'],
        mono: ['"JetBrains Mono"', 'ui-monospace', 'SFMono-Regular', 'monospace'],
      },
      fontSize: {
        // rem-based so they scale with the root size on very large screens
        '3xs': '0.625rem',
        '2xs': '0.6875rem',
      },
      colors: {
        brand: {
          50: '#EEF0FF',
          100: '#E0E2FF',
          200: '#C7C9FE',
          300: '#A8A6FB',
          400: '#8E86F6',
          500: '#7466F1',
          600: '#6150E4',
          700: '#5140C6',
          800: '#41349E',
          900: '#372F7D',
          950: '#211C4A',
          indigo: '#6366F1',
          violet: '#8B5CF6',
          fuchsia: '#D946EF',
          warm: '#FDE68A',
        },
        canvas: {
          DEFAULT: '#F9F9F8',
          dark: '#0A0A0C',
        },
        surface: {
          DEFAULT: '#FFFFFF',
          muted: '#F3F3F2',
          dark: '#121216',
          'dark-raised': '#18181D',
        },
      },
      backgroundImage: {
        'brand-gradient': 'linear-gradient(135deg, #6366F1 0%, #8B5CF6 55%, #D946EF 100%)',
        'brand-gradient-soft': 'linear-gradient(135deg, #6366F1 0%, #8B5CF6 100%)',
      },
      borderRadius: {
        card: '1.125rem',
        sheet: '1.5rem',
      },
      boxShadow: {
        pill: '0 8px 32px -4px rgba(0, 0, 0, 0.06), 0 1px 2px rgba(0, 0, 0, 0.04)',
        'pill-dark': '0 12px 40px -4px rgba(0, 0, 0, 0.5), 0 0 0 1px rgba(255, 255, 255, 0.08)',
        card: '0 1px 2px rgba(16, 16, 24, 0.04), 0 6px 20px -10px rgba(16, 16, 24, 0.10)',
        'card-dark': '0 1px 0 rgba(255, 255, 255, 0.04) inset, 0 12px 32px -14px rgba(0, 0, 0, 0.6)',
        float: '0 18px 48px -12px rgba(16, 16, 24, 0.22), 0 2px 6px rgba(16, 16, 24, 0.06)',
        'float-dark': '0 24px 60px -12px rgba(0, 0, 0, 0.7), 0 0 0 1px rgba(255, 255, 255, 0.07)',
        glow: '0 8px 24px -8px rgba(124, 92, 246, 0.55)',
      },
      transitionTimingFunction: {
        'out-soft': 'cubic-bezier(0.22, 1, 0.36, 1)',
      },
    },
  },
  plugins: [],
};

export default config;
