import { Component, ElementRef, inject, input, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { MaskPipe } from '../../shared/privacy';
import { RupeeCoin } from '../../shared/rupee-coin';
import { changeClass, fmtInr, fmtNum, fmtPct, plusSign } from '../../shared/format';
import { Position } from './position';

/** Anchor id of the "Your holding" card. */
export const POSITION_ANCHOR = 'your-holding';

const UNIT: Record<string, [string, string]> = { stock: ['share', 'shares'], etf: ['share', 'shares'] };
const unitWord = (kind: string, qty: number) => (UNIT[kind] ?? ['unit', 'units'])[qty === 1 ? 0 : 1];

/**
 * Company page "Your holding" card (Overview tab, directly under the price chart), laid out like Groww's:
 *   row 1  "{qty} shares" / "Avg price ₹…"            ·  "₹{current value}" / "+₹{total P&L} ({%})"
 *   ───────
 *   row 2  (₹ coin) Today  [+₹{day P&L} ({%})]                     Open holding → ("Open →" on phones)
 * Signs and gain/loss colour, no arrows (like Groww). Several accounts: "N accounts" opens a menu listing each one.
 * Amounts and quantities follow "hide my values"; percentages stay visible. Renders nothing unless the user holds
 * the security (the parent passes `position` only once holdings have loaded; null / undefined = nothing, so unowned
 * stocks and indices never flash a card).
 */
@Component({
  selector: 'app-company-position',
  imports: [RouterLink, MaskPipe, RupeeCoin],
  host: {
    '(document:click)': 'onDocClick($event)',
    '(document:keydown.escape)': 'closeMenu(true)',
  },
  template: `
    @if (position(); as p) {
      <section [id]="anchor" class="card mb-4 scroll-mt-20 outline-none fade-up" aria-label="Your holding" tabindex="-1" data-pos="strip">
        <div class="flex items-start justify-between gap-3 px-4 py-3 md:px-5 md:py-4">
          <div class="min-w-0">
            <p class="price text-base md:text-lg font-bold leading-snug" data-pos="holding">{{ qty(p.qty) | mask:'qty' }} {{ unit(p.qty) }}</p>
            <p class="text-xs md:text-[13px] text-text-muted mt-0.5 whitespace-nowrap" data-pos="avg">Avg price <span class="price">{{ rupees(p.avgCost) | mask }}</span></p>
          </div>
          <div class="min-w-0 text-right">
            <p class="price text-base md:text-lg font-bold leading-snug whitespace-nowrap" data-pos="value">{{ inr0(p.value) | mask }}</p>
            <p class="price text-xs md:text-[13px] font-semibold mt-0.5 whitespace-nowrap" [class]="tone(p.pnl)" data-pos="pnl">{{ sign(p.pnl) }}{{ inr0(p.pnl) | mask }} ({{ pct(p.pnlPct) | mask:'pct' }})</p>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-x-2 gap-y-1.5 border-t border-divider px-4 py-2.5 md:px-5 text-[13px]">
          <app-rupee-coin size="md" data-pos="coin" />
          <span class="text-text-muted">Today</span>
          <span class="price font-semibold whitespace-nowrap rounded-control px-2 py-0.5" [class]="dayTone(p.dayPnl)" data-pos="day">
            @if (p.dayPnl !== null) { {{ sign(p.dayPnl) }}{{ inr0(p.dayPnl) | mask }} ({{ pct(p.dayPnlPct) | mask:'pct' }}) } @else { — }
          </span>

          <div class="relative shrink-0 ml-auto">
            @if (p.lines.length === 1) {
              <a class="link text-xs whitespace-nowrap" [routerLink]="['/holdings', p.lines[0].holdingId]" data-pos="open" aria-label="Open holding">Open<span class="hidden sm:inline"> holding</span> <i class="pi pi-arrow-right text-[10px]"></i></a>
            } @else {
              <button type="button" class="link text-xs whitespace-nowrap" [attr.aria-expanded]="menuOpen()" aria-haspopup="true"
                      aria-controls="pos-accounts" (click)="menuOpen.set(!menuOpen())" data-pos="open">
                {{ p.lines.length }} accounts <i class="pi text-[10px]" [class.pi-chevron-down]="!menuOpen()" [class.pi-chevron-up]="menuOpen()" aria-hidden="true"></i>
              </button>
              @if (menuOpen()) {
                <ul id="pos-accounts" class="card absolute right-0 top-full mt-1.5 z-20 w-64 max-w-[calc(100vw-2rem)] py-1 shadow-card fade-up" data-pos="accounts">
                  @for (l of p.lines; track l.holdingId) {
                    <li>
                      <a class="flex items-center justify-between gap-3 px-3 py-2 min-w-0 hover:bg-surface-hover" [routerLink]="['/holdings', l.holdingId]" (click)="closeMenu()">
                        <span class="min-w-0 truncate font-semibold">{{ l.accountLabel }}</span>
                        <span class="price text-xs text-text-muted shrink-0">{{ qty(l.qty) | mask:'qty' }} &#64; {{ rupees(l.avgCost) | mask }}</span>
                      </a>
                    </li>
                  }
                </ul>
              }
            }
          </div>
        </div>
      </section>
    }
  `,
})
export class CompanyPosition {
  private host = inject<ElementRef<HTMLElement>>(ElementRef);

  /** The folded position; null / undefined (not held, loading, index) renders nothing. */
  position = input<Position | null | undefined>(undefined);
  kind = input('stock');

  readonly anchor = POSITION_ANCHOR;
  /** "N accounts" menu (only when several accounts hold it). */
  menuOpen = signal(false);

  onDocClick(e: Event): void {
    if (this.menuOpen() && !this.host.nativeElement.contains(e.target as Node)) this.menuOpen.set(false);
  }
  closeMenu(fromEscape = false): void {
    if (!this.menuOpen()) return;
    this.menuOpen.set(false);
    if (fromEscape) this.host.nativeElement.querySelector<HTMLElement>('[data-pos="open"]')?.focus();
  }

  qty = (v: number) => fmtNum(v, 4);
  unit = (q: number) => unitWord(this.kind(), q);
  rupees = (v: number) => fmtInr(v, 2);
  /** Whole rupees without sign (the sign is printed outside the mask, so direction stays visible when hidden). */
  inr0 = (v: number) => fmtInr(Math.abs(v), 0);
  sign = (v: number) => (v < 0 ? '-' : plusSign(v));
  /** Unsigned, 2 decimals (the sign is already in front of the amount, like Groww: "+₹188 (0.19%)"). */
  pct = (v: number | null) => fmtPct(v === null ? null : Math.abs(v), false, 2);
  tone = changeClass;
  /** Today's tinted chip: gain / loss colour on its soft background; flat or unknown = muted. */
  dayTone = (v: number | null) => (v !== null && v > 0 ? 'bg-gain-soft text-gain' : v !== null && v < 0 ? 'bg-loss-soft text-loss' : 'bg-surface-muted text-text-muted');
}
