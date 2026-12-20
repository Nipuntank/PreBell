import { NgTemplateOutlet } from '@angular/common';
import { Component, input } from '@angular/core';

/**
 * Card header: accent icon chip + 600 title (`.card-title`), with optional actions on the right.
 * The title is projected, so it can hold interpolation, a muted note or a count badge.
 *
 *   <app-card-header icon="pi pi-bell" class="mb-3">Recent alerts</app-card-header>
 *   <app-card-header icon="pi pi-megaphone" headingId="ln-title">
 *     News &amp; filings <span class="text-xs font-normal text-text-muted">· last 7 days</span>
 *     <a actions routerLink="/news" class="link text-xs">All news →</a>
 *   </app-card-header>
 *
 * `level` picks the heading element (h2 default, h3, or div for a non-heading label); `headingId` lets the
 * card's `aria-labelledby` point at it. Put spacing (mb-3 …) on the host.
 */
@Component({
  selector: 'app-card-header',
  host: { class: 'flex flex-wrap items-center justify-between gap-2' },
  template: `
    <ng-template #inner>
      <span class="chip-icon" [class]="iconClass()" aria-hidden="true"><i [class]="icon()"></i></span>
      <ng-content />
    </ng-template>
    @switch (level()) {
      @case ('h3') { <h3 class="card-title min-w-0" [attr.id]="headingId()"><ng-container [ngTemplateOutlet]="inner" /></h3> }
      @case ('div') { <div class="card-title min-w-0" [attr.id]="headingId()"><ng-container [ngTemplateOutlet]="inner" /></div> }
      @default { <h2 class="card-title min-w-0" [attr.id]="headingId()"><ng-container [ngTemplateOutlet]="inner" /></h2> }
    }
    <ng-content select="[actions]" />
  `,
  imports: [NgTemplateOutlet],
})
export class CardHeader {
  /** PrimeIcons class for the chip, e.g. 'pi pi-bell'. */
  icon = input.required<string>();
  /** Extra classes for the chip (e.g. '!bg-loss-soft !text-loss' for a danger card). */
  iconClass = input('');
  level = input<'h2' | 'h3' | 'div'>('h2');
  headingId = input<string | null>(null);
}
