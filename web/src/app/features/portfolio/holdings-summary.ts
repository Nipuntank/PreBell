import { Component, input, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { MenuItem } from 'primeng/api';
import { Menu } from 'primeng/menu';
import { changeClass, toNum } from '../../shared/format';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { FlashDirective } from '../../shared/motion.directives';
import { MaskPipe, PrivacyToggle } from '../../shared/privacy';
import { MenuRow } from './menu-row';

/** The numbers the summary card shows (an `AccountSummary` fits). `dayChange` null = no 1D move known: shows "—". */
export interface SummaryTotals {
  count: number;
  value: number;
  invested: number;
  pnl: number;
  pnlPct: number | null;
  dayChange: number | null;
  dayChangePct: number | null;
}

/** "+" / "−" glued to an unsigned amount (Groww: "+₹2,283.40 (0.58%)"); '' for zero or missing. */
export function signTight(v: string | number | null | undefined): string {
  const x = toNum(v);
  return x === null || x === 0 ? '' : x > 0 ? '+' : '−';
}

/**
 * Groww-style summary card shared by Holdings and Mutual funds:
 * "TITLE (n) ▾" scope menu (plain "TITLE (n)" when there is under 2 scopes) over the current value; on the right three round buttons — eye (hide values), portfolio
 * analysis, "⋮" (page actions); dashed divider, then 1D returns / Total returns / Invested (stacked label | value rows
 * on phones, three columns from 1024px). Amounts go through the privacy `mask` pipe.
 */
@Component({
  selector: 'p2-holdings-summary',
  imports: [RouterLink, Menu, InrPipe, PctPipe, MaskPipe, PrivacyToggle, FlashDirective, MenuRow],
  styles: [`
    :host { display: block; }
    .scope-btn { display: inline-flex; align-items: center; gap: 0.375rem; font-size: 0.75rem; font-weight: 600; letter-spacing: 0.08em;
      text-transform: uppercase; color: var(--text-muted); border-radius: var(--radius-control); cursor: pointer; transition: color .15s; }
    .scope-btn:hover, .scope-btn[aria-expanded='true'] { color: var(--text); }
    .scope-btn .pi { font-size: 0.625rem; }
    .scope-static, .scope-static:hover { cursor: default; color: var(--text-muted); }
    .sum-btn { display: inline-flex; align-items: center; justify-content: center; width: 2.5rem; height: 2.5rem; border-radius: 999px;
      border: 1px solid var(--border-control); background: var(--surface); color: var(--text-muted); transition: background-color .15s, color .15s; }
    .sum-btn:hover, .sum-btn[aria-expanded='true'] { background: var(--surface-hover); color: var(--text); }
    .sum-btn .pi { font-size: 1.125rem; }
    .sum-rows { display: flex; flex-direction: column; gap: 0.75rem; margin: 0; }
    .sum-row { display: flex; align-items: baseline; justify-content: space-between; gap: 1rem; min-width: 0; }
    .sum-row dt { font-size: 0.875rem; color: var(--text-muted); white-space: nowrap; }
    .sum-row dd { margin: 0; font-size: 0.9375rem; font-weight: 600; text-align: right; white-space: nowrap; min-width: 0; }
    @media (min-width: 64rem) {
      .sum-rows { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1.5rem; }
      .sum-row { flex-direction: column; align-items: flex-start; gap: 0.25rem; }
      .sum-row dd { text-align: left; font-size: 1.125rem; }
    }
  `],
  template: `
    @let s = totals();
    <section class="card p-4 md:p-5 mb-3 fade-up" [attr.aria-label]="label() + ' summary'">
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0">
          @if (scopeItems().length > 1) {
            <button type="button" class="scope-btn" aria-haspopup="menu" [attr.aria-expanded]="scopeOpen()"
                    [attr.aria-label]="title() + ', ' + s.count + ' ' + noun() + '. Change scope'" (click)="scopeMenu.toggle($event)">
              <span>{{ title() }} (<span class="price">{{ s.count }}</span>)</span><i class="pi pi-chevron-down" aria-hidden="true"></i>
            </button>
            <p-menu #scopeMenu [model]="scopeItems()" [popup]="true" appendTo="body" styleClass="holding-menu" [ariaLabel]="label() + ' scope'"
                    (onShow)="scopeOpen.set(true)" (onHide)="scopeOpen.set(false)">
              <ng-template #item let-item><a [p2MenuRow]="item"></a></ng-template>
            </p-menu>
          } @else {
            <!-- nothing to choose between: same label, no chevron / menu -->
            <div class="scope-btn scope-static"><span>{{ title() }} (<span class="price">{{ s.count }}</span>)</span></div>
          }
          <div class="mt-1 text-[1.75rem] leading-9 md:text-4xl md:leading-[2.75rem] font-bold tracking-tight price truncate" [appFlash]="s.value"
               [title]="valueTitle()">{{ s.value | inr:0 | mask }}</div>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <app-privacy-toggle [round]="true" />
          <a routerLink="/analysis" class="sum-btn" aria-label="Portfolio analysis" title="Portfolio analysis"><i class="pi pi-chart-bar" aria-hidden="true"></i></a>
          <button type="button" class="sum-btn" aria-haspopup="menu" [attr.aria-expanded]="moreOpen()" [attr.aria-label]="'More ' + noun() + ' actions'" title="More"
                  (click)="moreMenu.toggle($event)"><i class="pi pi-ellipsis-v" aria-hidden="true"></i></button>
          <p-menu #moreMenu [model]="moreItems()" [popup]="true" appendTo="body" styleClass="holding-menu" [ariaLabel]="'More ' + noun() + ' actions'"
                  (onShow)="moreOpen.set(true)" (onHide)="moreOpen.set(false)">
            <ng-template #item let-item><a [p2MenuRow]="item"></a></ng-template>
          </p-menu>
        </div>
      </div>
      <div class="sum-dash my-4 border-t border-dashed border-divider" aria-hidden="true"></div>
      <dl class="sum-rows">
        <div class="sum-row">
          <dt>1D returns</dt>
          @if (s.dayChange === null) {
            <dd class="price text-text-faint" [title]="dayMissingHint()">—</dd>
          } @else {
            <dd class="price" [class]="tone(s.dayChange)" [appFlash]="s.dayChange">{{ signT(s.dayChange) }}{{ abs(s.dayChange) | inr | mask }}@if (s.dayChangePct !== null) { ({{ abs(s.dayChangePct) | pct:false | mask:'pct' }})}</dd>
          }
        </div>
        <div class="sum-row">
          <dt>Total returns</dt>
          <dd class="price" [class]="tone(s.pnl)" [appFlash]="s.pnl">{{ signT(s.pnl) }}{{ abs(s.pnl) | inr | mask }}@if (s.pnlPct !== null) { ({{ abs(s.pnlPct) | pct:false | mask:'pct' }})}</dd>
        </div>
        <div class="sum-row">
          <dt>Invested</dt>
          <dd class="price text-text">{{ s.invested | inr:0 | mask }}</dd>
        </div>
      </dl>
    </section>
  `,
})
export class HoldingsSummary {
  /** Scope button text, e.g. "Holdings", "Mutual funds", "Equity" (shown upper-case). */
  title = input.required<string>();
  totals = input.required<SummaryTotals>();
  /** Scope menu rows (state.active = check, state.count = count on the right); with fewer than 2 the label has no menu. */
  scopeItems = input<MenuItem[]>([]);
  /** "⋮" menu rows. */
  moreItems = input<MenuItem[]>([]);
  /** Tooltip of the big value, e.g. "Current value · Zerodha". */
  valueTitle = input('Current value');
  /** Region name: aria-label "<label> summary", menus "<label> scope". */
  label = input('Holdings');
  /** Plural noun for screen readers: "33 holdings", "More holdings actions". */
  noun = input('holdings');
  dayMissingHint = input('No 1D move yet');

  scopeOpen = signal(false);
  moreOpen = signal(false);

  tone = changeClass;
  signT = signTight;
  abs(v: string | number | null | undefined): number | null {
    const x = toNum(v);
    return x === null ? null : Math.abs(x);
  }
}
