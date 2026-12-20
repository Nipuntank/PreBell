import { Component, input } from '@angular/core';

export type RupeeCoinSize = 'sm' | 'md';

/**
 * A small gold ₹ coin (Groww-style marker in front of a price / "Today" line). Decorative only (aria-hidden):
 * put the meaning in the text next to it. Gold disc (`--gold`), lighter rim (`--warn-border`), ₹ in the surface
 * colour, so it follows light / dark themes without a hard-coded colour.
 *
 *   <app-rupee-coin />              → 16px (sm, default) — list rows / cards
 *   <app-rupee-coin size="md" />    → 20px — "Your holding" card
 */
@Component({
  selector: 'app-rupee-coin',
  host: { 'aria-hidden': 'true', '[class.md]': "size() === 'md'" },
  template: `₹`,
  styles: `
    :host {
      display: inline-grid; place-items: center; flex: none;
      width: 1rem; height: 1rem; border-radius: 9999px;
      background: var(--gold); color: var(--surface);
      box-shadow: inset 0 0 0 1.5px var(--warn-border);
      font: 700 0.625rem/1 var(--font-ui); user-select: none;
    }
    :host(.md) { width: 1.25rem; height: 1.25rem; font-size: 0.75rem; box-shadow: inset 0 0 0 2px var(--warn-border); }
  `,
})
export class RupeeCoin {
  /** 'sm' = 16px (default), 'md' = 20px. */
  size = input<RupeeCoinSize>('sm');
}
