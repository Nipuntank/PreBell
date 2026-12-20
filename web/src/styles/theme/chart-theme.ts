/**
 * Chart theming: reads the live token values (tokens.css) at runtime so echarts and
 * lightweight-charts (which need real colour strings, not var()) follow the theme.
 *
 * Re-render on theme change by reading `ThemeService.resolved()` inside the computed /
 * effect that builds the chart options, then call readChartTheme() there.
 */

export interface ChartTheme {
  bg: string;
  surface: string;
  surfaceMuted: string;
  border: string;
  text: string;
  textMuted: string;
  textFaint: string;
  accent: string;
  secondary: string;
  secondarySoft: string;
  gain: string;
  loss: string;
  gold: string;
  silver: string;
  info: string;
  font: string;
  /** Categorical palette for multi-series charts (teal first, per the README). */
  palette: string[];
}

/** Value of a CSS custom property on <html>, e.g. cssVar('--secondary') → '#0F766E'. */
export function cssVar(name: string, el: Element = document.documentElement): string {
  return getComputedStyle(el).getPropertyValue(name).trim();
}

/** Accepts '#hex', '--token' or 'var(--token)' and returns a concrete colour. */
export function resolveColor(c: string): string {
  const m = /^var\((--[\w-]+)\)$/.exec(c.trim());
  const name = m ? m[1] : c.startsWith('--') ? c : null;
  return name ? cssVar(name) || c : c;
}

function parseHex(hex: string): [number, number, number] | null {
  const h = hex.replace('#', '').trim();
  const full = h.length === 3 ? h.split('').map((x) => x + x).join('') : h.slice(0, 6);
  if (!/^[0-9a-f]{6}$/i.test(full)) return null;
  return [0, 2, 4].map((i) => parseInt(full.slice(i, i + 2), 16)) as [number, number, number];
}

/** '#0F766E', 0.2 → 'rgba(15,118,110,0.2)'. Non-hex input is returned unchanged. */
export function withAlpha(color: string, alpha: number): string {
  const rgb = parseHex(color);
  return rgb ? `rgba(${rgb[0]},${rgb[1]},${rgb[2]},${alpha})` : color;
}

/** Linear mix of two hex colours (t = 0 → a, 1 → b). */
export function mix(a: string, b: string, t: number): string {
  const x = parseHex(a);
  const y = parseHex(b);
  if (!x || !y) return a;
  const c = x.map((v, i) => Math.round(v + (y[i] - v) * t));
  return '#' + c.map((v) => v.toString(16).padStart(2, '0')).join('');
}

export function readChartTheme(): ChartTheme {
  const v = (n: string) => cssVar(n);
  const t = {
    bg: v('--bg'), surface: v('--surface'), surfaceMuted: v('--surface-muted'), border: v('--border'),
    text: v('--text'), textMuted: v('--text-muted'), textFaint: v('--text-faint'),
    accent: v('--accent'), secondary: v('--secondary'), secondarySoft: v('--secondary-soft'),
    gain: v('--gain'), loss: v('--loss'), gold: v('--gold'), silver: v('--silver'), info: v('--info'),
    font: v('--font-ui') || 'system-ui, sans-serif',
  };
  const palette = [
    t.secondary, t.accent, t.info, t.gold, t.silver,
    mix(t.secondary, t.text, 0.45), mix(t.accent, t.gold, 0.5), mix(t.info, t.secondary, 0.5),
    mix(t.accent, t.text, 0.4), mix(t.gold, t.text, 0.4), mix(t.silver, t.text, 0.4), t.textFaint,
  ];
  return { ...t, palette };
}

/** Base echarts option fragment: text, tooltip, legend and axis colours from the tokens. Spread it first. */
export function echartsBase(t: ChartTheme = readChartTheme()) {
  const axis = {
    axisLine: { lineStyle: { color: t.border } },
    axisTick: { lineStyle: { color: t.border } },
    axisLabel: { color: t.textMuted },
    splitLine: { lineStyle: { color: t.border, opacity: 0.6 } },
    nameTextStyle: { color: t.textMuted },
  };
  return {
    color: t.palette,
    backgroundColor: 'transparent',
    textStyle: { fontFamily: t.font, color: t.textMuted },
    tooltip: {
      backgroundColor: t.surface,
      borderColor: t.border,
      textStyle: { color: t.text, fontFamily: t.font },
      extraCssText: 'box-shadow: var(--shadow-card); border-radius: var(--radius-control);',
    },
    legend: { textStyle: { color: t.textMuted, fontSize: 11 }, pageTextStyle: { color: t.textMuted } },
    axis,
  };
}

/** lightweight-charts layout/grid options from the tokens. */
export function lwcOptions(t: ChartTheme = readChartTheme()) {
  return {
    layout: { textColor: t.textMuted, fontFamily: t.font, fontSize: 11 },
    grid: { vertLines: { visible: false }, horzLines: { color: withAlpha(t.border, 0.7) } },
    crosshair: {
      vertLine: { color: t.textFaint, labelBackgroundColor: t.text },
      horzLine: { color: t.textFaint, labelBackgroundColor: t.text },
    },
  };
}
