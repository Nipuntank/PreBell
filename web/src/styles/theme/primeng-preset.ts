import { definePreset } from '@primeuix/themes';
import Aura from '@primeuix/themes/aura';

/**
 * PrimeNG preset over Aura that reads the PreBell tokens (tokens.css).
 *
 * Aura 3.x resolves light/dark with CSS light-dark(), which follows `color-scheme`.
 * tokens.css sets color-scheme from html[data-theme] (and the OS when unset), and most
 * semantic tokens below point straight at our CSS variables, so PrimeNG components
 * recolour together with the rest of the app.
 */

/** Warm surface scales: light (bg → text) and dark (text → bg), aligned with tokens.css. */
const LIGHT = {
  0: '#FFFFFF', 50: '#FBF3EA', 100: '#F6EEE4', 200: '#E3D2BF', 300: '#D9C5B0', 400: '#A89484',
  500: '#7C685B', 600: '#5A463A', 700: '#47362A', 800: '#34251B', 900: '#1F1410', 950: '#140C08',
} as const;
const DARK = {
  0: '#FFFFFF', 50: '#F6EEE6', 100: '#E9DCD0', 200: '#D3C2B4', 300: '#C9BAAC', 400: '#9C8B7C',
  500: '#7F6D5F', 600: '#5A4A3E', 700: '#3A3028', 800: '#26201A', 900: '#1D1814', 950: '#14100D',
} as const;
type Step = keyof typeof LIGHT;
const steps = Object.keys(LIGHT).map(Number) as Step[];
const surface = Object.fromEntries(
  steps.map((k) => [k, k === 0 ? '#ffffff' : `light-dark(${LIGHT[k]}, ${DARK[k]})`]),
);

export const PreBellPreset = definePreset(Aura, {
  semantic: {
    // Saffron: Tailwind orange matches the tokens (600 = light accent, 400 = dark accent).
    primary: {
      50: '{orange.50}', 100: '{orange.100}', 200: '{orange.200}', 300: '{orange.300}', 400: '{orange.400}',
      500: '{orange.500}', 600: '{orange.600}', 700: '{orange.700}', 800: '{orange.800}', 900: '{orange.900}',
      950: '{orange.950}',
      color: 'var(--accent)',
      contrastColor: 'var(--on-accent)',
      hoverColor: 'var(--accent-hover)',
      activeColor: 'var(--accent-hover)',
    },
    focusRing: {
      width: '2px',
      color: 'color-mix(in srgb, var(--accent) 75%, transparent)',
      offset: '2px',
      shadow: '0 0 0 5px color-mix(in srgb, var(--accent) 18%, transparent)',
    },
    surface,
    highlight: {
      background: 'var(--selected)',
      focusBackground: 'var(--selected)',
      color: 'var(--selected-text)',
      focusColor: 'var(--selected-text)',
    },
    text: {
      color: 'var(--text)',
      hoverColor: 'var(--text)',
      mutedColor: 'var(--text-muted)',
      hoverMutedColor: 'var(--text)',
    },
    content: {
      background: 'var(--surface)',
      hoverBackground: 'var(--surface-hover)',
      borderColor: 'var(--border)',
      color: 'var(--text)',
      hoverColor: 'var(--text)',
    },
    formField: {
      background: 'var(--surface)',
      disabledBackground: 'var(--surface-muted)',
      filledBackground: 'var(--surface-muted)',
      filledHoverBackground: 'var(--surface-muted)',
      filledFocusBackground: 'var(--surface-muted)',
      borderColor: 'var(--border-control)',
      hoverBorderColor: 'var(--text-faint)',
      focusBorderColor: 'var(--accent)',
      invalidBorderColor: 'var(--loss)',
      color: 'var(--text)',
      disabledColor: 'var(--text-faint)',
      placeholderColor: 'var(--text-faint)',
      invalidPlaceholderColor: 'var(--loss)',
      floatLabelColor: 'var(--text-muted)',
      floatLabelFocusColor: 'var(--accent-text)',
      floatLabelActiveColor: 'var(--text-muted)',
      iconColor: 'var(--text-muted)',
      borderRadius: 'var(--radius-control)',
      shadow: 'none',
    },
    list: {
      option: { focusBackground: 'var(--surface-hover)' },
    },
    navigation: {
      item: { focusBackground: 'var(--surface-hover)', activeBackground: 'var(--selected)', activeColor: 'var(--selected-text)' },
    },
    overlay: {
      select: { background: 'var(--surface)', borderColor: 'var(--border)', color: 'var(--text)' },
      popover: { background: 'var(--surface)', borderColor: 'var(--border)', color: 'var(--text)' },
      modal: { background: 'var(--surface)', borderColor: 'var(--border)', color: 'var(--text)' },
    },
  },
  components: {
    // p-message: warn = the token warn banner, error = loss, success/info = teal secondary.
    message: {
      warn: { background: 'var(--warn-bg)', borderColor: 'var(--warn-border)', color: 'var(--warn-text)', simple: { color: 'var(--warn-text)' }, outlined: { color: 'var(--warn-text)', borderColor: 'var(--warn-border)' } },
      error: { background: 'var(--loss-soft)', borderColor: 'color-mix(in srgb, var(--loss) 35%, transparent)', color: 'var(--loss)', simple: { color: 'var(--loss)' }, outlined: { color: 'var(--loss)', borderColor: 'var(--loss)' } },
      success: { background: 'var(--secondary-soft)', borderColor: 'color-mix(in srgb, var(--secondary) 35%, transparent)', color: 'var(--secondary)', simple: { color: 'var(--secondary)' }, outlined: { color: 'var(--secondary)', borderColor: 'var(--secondary)' } },
      info: { background: 'var(--secondary-soft)', borderColor: 'color-mix(in srgb, var(--secondary) 35%, transparent)', color: 'var(--secondary)', simple: { color: 'var(--secondary)' }, outlined: { color: 'var(--secondary)', borderColor: 'var(--secondary)' } },
      text: { fontWeight: '600' },
    },
    // Buttons: Aura's red.500 danger and grey outlined-secondary miss AA on white; use the tokens.
    // Outlined secondary = the theme's secondary button (card bg, primary text, control border).
    button: {
      root: {
        danger: {
          background: 'var(--loss)', hoverBackground: 'color-mix(in srgb, var(--loss) 85%, var(--text))', activeBackground: 'color-mix(in srgb, var(--loss) 75%, var(--text))',
          borderColor: 'var(--loss)', hoverBorderColor: 'color-mix(in srgb, var(--loss) 85%, var(--text))', activeBorderColor: 'color-mix(in srgb, var(--loss) 75%, var(--text))',
          color: 'var(--surface)', hoverColor: 'var(--surface)', activeColor: 'var(--surface)',
          focusRing: { color: 'var(--loss)', shadow: 'none' },
        },
      },
      outlined: {
        primary: { color: 'var(--accent-text)', borderColor: 'color-mix(in srgb, var(--accent) 45%, transparent)', hoverBackground: 'var(--accent-soft)', activeBackground: 'var(--accent-soft)' },
        secondary: { color: 'var(--text)', borderColor: 'var(--border-control)', hoverBackground: 'var(--surface-hover)', activeBackground: 'var(--surface-muted)' },
        danger: { color: 'var(--loss)', borderColor: 'color-mix(in srgb, var(--loss) 40%, transparent)', hoverBackground: 'var(--loss-soft)', activeBackground: 'var(--loss-soft)' },
      },
      text: {
        primary: { color: 'var(--accent-text)', hoverBackground: 'var(--accent-soft)', activeBackground: 'var(--accent-soft)' },
        danger: { color: 'var(--loss)', hoverBackground: 'var(--loss-soft)', activeBackground: 'var(--loss-soft)' },
      },
      link: { color: 'var(--accent-text)', hoverColor: 'var(--accent-text)', activeColor: 'var(--accent-text)' },
    },
    // Toasts: same colours as p-message (Aura's green.600 / yellow.600 summaries are under 4.5:1).
    toast: {
      success: { background: 'var(--secondary-soft)', borderColor: 'color-mix(in srgb, var(--secondary) 35%, transparent)', color: 'var(--secondary)', detailColor: 'var(--text)', closeButton: { hoverBackground: 'color-mix(in srgb, var(--secondary) 12%, transparent)', focusRing: { color: 'var(--secondary)', shadow: 'none' } } },
      info: { background: 'var(--secondary-soft)', borderColor: 'color-mix(in srgb, var(--secondary) 35%, transparent)', color: 'var(--secondary)', detailColor: 'var(--text)', closeButton: { hoverBackground: 'color-mix(in srgb, var(--secondary) 12%, transparent)', focusRing: { color: 'var(--secondary)', shadow: 'none' } } },
      warn: { background: 'var(--warn-bg)', borderColor: 'var(--warn-border)', color: 'var(--warn-text)', detailColor: 'var(--text)', closeButton: { hoverBackground: 'color-mix(in srgb, var(--warn-text) 12%, transparent)', focusRing: { color: 'var(--warn-text)', shadow: 'none' } } },
      error: { background: 'var(--loss-soft)', borderColor: 'color-mix(in srgb, var(--loss) 35%, transparent)', color: 'var(--loss)', detailColor: 'var(--text)', closeButton: { hoverBackground: 'color-mix(in srgb, var(--loss) 12%, transparent)', focusRing: { color: 'var(--loss)', shadow: 'none' } } },
    },
  },
});

/** providePrimeNG options: dark when html[data-theme="dark"] (ThemeService always writes the resolved theme). */
export const PRIMENG_THEME = {
  preset: PreBellPreset,
  options: { darkModeSelector: '[data-theme="dark"]', cssLayer: false },
} as const;
