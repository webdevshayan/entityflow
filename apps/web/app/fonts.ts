// Self-hosted fonts (issue #42 review fix). Both typefaces ship from this
// origin instead of fonts.googleapis.com: the production CSP in vercel.json
// (`style-src 'self' 'unsafe-inline'; font-src 'self' data:`) refuses the
// remote stylesheet and font files, which silently degraded Inter to system
// sans — and would have degraded every icon font glyph to raw ligature text.
// Serving the fonts same-origin keeps the CSP untouched and removes two
// render-blocking third-party round-trips.
//
// Inter is the vendored latin subset of the variable font (wght 100-900)
// published on Google Fonts; the Material Symbols icon set is not a font at
// all — components/icons.tsx renders the same glyphs as inline SVG.
import localFont from 'next/font/local';

export const inter = localFont({
  src: './fonts/inter-latin-var.woff2',
  weight: '100 900',
  style: 'normal',
  display: 'swap',
  variable: '--font-inter',
  fallback: ['system-ui', 'Arial', 'sans-serif'],
});
