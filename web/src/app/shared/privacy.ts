import { Component, inject, input, Pipe, PipeTransform } from '@angular/core';
import { PrivacyService } from '../core/privacy.service';

/**
 * "Hide my values" masking. The user's OWN money and quantities are masked; market data
 * (stock prices, index levels, market % moves, news, buy zones) never is.
 *
 *   {{ o.totals.value | inr:0 | mask }}            → ₹ ••••••   (money, default)
 *   {{ h.qty | num | mask:'qty' }}                  → ••
 *   {{ h.pnlPct | pct | mask:'pct' }}               → stays visible unless MASK_RETURN_PCT is flipped
 *   {{ text | mask:'text' }}                        → ••••
 *   {{ note | mask:'prose' }}                       → free text with its ₹ amounts and "N shares/units" masked
 *   [innerHTML]="md | mask:'report' | markdown"     → prose mask only under "…portfolio…" / "Your position" headings
 *   <app-privacy-toggle />                          → the eye button
 *
 * The pipe is impure and reads `PrivacyService.hidden()`, so toggling updates every binding at once.
 * In TS (chart tooltips, axis labels): `maskValue(text, privacy.hidden(), 'money')`.
 */

/** Money mask: about as wide as "₹1,23,456" so nothing jumps. */
export const MASK_MONEY = '₹ ••••••';
/** Quantity / units / counts mask. */
export const MASK_QTY = '••';
/** Generic text mask (statuses, labels that reveal holdings). */
export const MASK_TEXT = '••••';
/** Percent mask (only used when MASK_RETURN_PCT is true). */
export const MASK_PCT = '••%';

/**
 * Groww-style: hiding values keeps the user's return PERCENTAGES visible (P&L %, day %, XIRR,
 * weights) and hides the amounts. Flip to `true` to mask those percentages too.
 */
export const MASK_RETURN_PCT = false;

export type MaskKind = 'money' | 'qty' | 'pct' | 'text' | 'prose' | 'report';

// ₹ amounts, except per-share / per-unit figures (market data such as a dividend of ₹12.50/share).
const PROSE_MONEY = /(?:₹|\bRs\.?|\bINR)\s?-?[\d,]*\d(?:\.\d+)?(?:\s?(?:lakh|lac|crore|cr|k)\b)?(?!\d|[.,]\d|\s?\/\s?(?:share|unit)|\s?per\s(?:share|unit))/gi;
const PROSE_QTY = /\b\d[\d,]*(?:\.\d+)?(\s+(?:shares?|units?|qty)\b)/gi;
const PROSE_PCT = /[+-]?\d+(?:\.\d+)?\s?%/g;

/** Free text with the user's amounts in it (AI notes, report lines): ₹ amounts and "N shares" are masked, words stay. */
export function maskProse(text: string): string {
  let out = text.replace(PROSE_MONEY, MASK_MONEY).replace(PROSE_QTY, MASK_QTY + '$1');
  if (MASK_RETURN_PCT) out = out.replace(PROSE_PCT, MASK_PCT);
  return out;
}

/** Markdown headings whose section is about the user's own holdings (report "Fit with my portfolio"). */
const PERSONAL_HEADING = /portfolio|your (?:position|holding)|my (?:position|holding)/i;

/** Markdown report: prose-masks only the sections under a personal heading; market sections stay readable. */
export function maskReport(md: string): string {
  let level = 0; // > 0 while inside a personal section of that heading level
  return md.split('\n').map((line) => {
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      if (level && h[1].length <= level) level = 0;
      if (!level && PERSONAL_HEADING.test(h[2])) level = h[1].length;
      return line;
    }
    return level ? maskProse(line) : line;
  }).join('\n');
}

/** The masked form of an already formatted value; '—' / '' (no value) are left as they are. */
export function maskValue(text: string | number | null | undefined, hidden: boolean, kind: MaskKind = 'money'): string {
  const s = text === null || text === undefined ? '' : String(text);
  if (!hidden || s === '' || s === '—') return s;
  switch (kind) {
    case 'qty': return MASK_QTY;
    case 'text': return MASK_TEXT;
    case 'pct': return MASK_RETURN_PCT ? MASK_PCT : s;
    case 'prose': return maskProse(s);
    case 'report': return maskReport(s);
    default: return MASK_MONEY;
  }
}

/** `{{ x | inr:0 | mask }}` — chain after the formatting pipe. Kinds: 'money' (default), 'qty', 'pct', 'text', 'prose', 'report'. */
@Pipe({ name: 'mask', pure: false })
export class MaskPipe implements PipeTransform {
  private privacy = inject(PrivacyService);
  transform(v: string | number | null | undefined, kind: MaskKind = 'money'): string {
    return maskValue(v, this.privacy.hidden(), kind);
  }
}

/** Eye / eye-slash button that hides or shows the user's values everywhere (Shift+H does the same). */
@Component({
  selector: 'app-privacy-toggle',
  host: { class: 'inline-flex' },
  template: `
    <button type="button" class="icon-btn priv-toggle" [class.priv-toggle-on]="privacy.hidden()" [class.priv-toggle-label]="label()" [class.rounded-full]="round()"
            [attr.aria-pressed]="privacy.hidden()" [attr.aria-label]="privacy.hidden() ? 'Show values' : 'Hide values'"
            [title]="(privacy.hidden() ? 'Show values' : 'Hide values') + ' (Shift+H)'" (click)="privacy.toggle()">
      <i class="pi" [class.pi-eye]="!privacy.hidden()" [class.pi-eye-slash]="privacy.hidden()" aria-hidden="true"></i>
      @if (label()) { <span class="text-xs font-semibold">{{ privacy.hidden() ? 'Show' : 'Hide' }}</span> }
    </button>
  `,
})
export class PrivacyToggle {
  readonly privacy = inject(PrivacyService);
  /** Show a "Hide"/"Show" word next to the icon. */
  label = input(false);
  /** Circular button (Holdings summary card, Groww-style) instead of the rounded square. */
  round = input(false);
}
