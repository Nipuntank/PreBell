/**
 * Tone helpers for pills and badges: one place that maps a meaning (gain / loss / caution / neutral)
 * to the theme's soft background + text + border utilities. Pair the classes with `border` and
 * `rounded-full` on the element; gain/loss colours always travel with a sign or an arrow.
 */

export type Tone = 'gain' | 'loss' | 'warn' | 'neutral' | 'muted';

/** Soft background + text + border classes per tone. */
export const TONE_PILL: Record<Tone, string> = {
  gain: 'bg-gain-soft text-gain border-gain/30',
  loss: 'bg-loss-soft text-loss border-loss/30',
  warn: 'bg-warn-bg text-warn-text border-warn-border',
  neutral: 'bg-surface-muted text-text border-border',
  muted: 'bg-surface-muted text-text-muted border-border',
};

/** Tone of an AI impact / mood direction: positive → gain, negative → loss, mixed → warn. */
export function directionToneOf(d: string | null | undefined): Tone {
  switch (d) {
    case 'positive': return 'gain';
    case 'negative': return 'loss';
    case 'mixed': return 'warn';
    default: return 'neutral';
  }
}

/** Pill classes for an impact direction (positive / negative / mixed / neutral). */
export function directionTone(d: string | null | undefined): string {
  return TONE_PILL[directionToneOf(d)];
}

/** ▲ positive, ▼ negative, ◆ mixed, • otherwise. */
export function directionArrow(d: string | null | undefined): string {
  return d === 'positive' ? '▲' : d === 'negative' ? '▼' : d === 'mixed' ? '◆' : '•';
}

/** Tone of a signal code or holding label: buy / accumulate → gain, hold / wait / review → warn, avoid / consider exit → loss. */
export function signalToneOf(s: string | null | undefined): Tone {
  switch ((s ?? '').toLowerCase()) {
    case 'buy':
    case 'accumulate':
      return 'gain';
    case 'hold':
    case 'wait':
    case 'review':
      return 'warn';
    case 'avoid':
    case 'consider exit':
      return 'loss';
    default:
      return 'muted';
  }
}

/** Pill classes for a signal (green / amber / red). Accepts a signal code or a holding label. */
export function signalTone(s: string | null | undefined): string {
  return TONE_PILL[signalToneOf(s)];
}

/** "Buy", "Accumulate" … ('—' when missing). */
export function signalLabel(s: string | null | undefined): string {
  if (!s) return '—';
  return s.charAt(0).toUpperCase() + s.slice(1);
}
