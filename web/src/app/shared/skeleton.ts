import { Component, computed, input } from '@angular/core';

/**
 * Shimmer placeholders while a page loads.
 *   <app-skeleton />                     → 4 text lines
 *   <app-skeleton variant="tiles" [count]="7" />  → grid of stat tiles
 *   <app-skeleton variant="cards" [count]="3" />  → cards with a header + lines
 *   <app-skeleton variant="table" [count]="6" />  → table rows
 */
@Component({
  selector: 'app-skeleton',
  host: { 'aria-busy': 'true', 'aria-live': 'polite', class: 'block' },
  template: `
    <span class="sr-only">Loading…</span>
    @switch (variant()) {
      @case ('tiles') {
        <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-7 gap-3">
          @for (i of items(); track i) {
            <div class="card p-3 space-y-2">
              <span class="skeleton h-3 w-2/3"></span><span class="skeleton h-5 w-4/5"></span><span class="skeleton h-3 w-1/2"></span>
            </div>
          }
        </div>
      }
      @case ('cards') {
        <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          @for (i of items(); track i) {
            <div class="card p-4 space-y-3">
              <div class="flex items-center gap-2"><span class="skeleton h-7 w-7"></span><span class="skeleton h-4 w-1/3"></span></div>
              <span class="skeleton h-3 w-full"></span><span class="skeleton h-3 w-5/6"></span><span class="skeleton h-3 w-2/3"></span>
            </div>
          }
        </div>
      }
      @case ('table') {
        <div class="card p-4 space-y-3">
          <span class="skeleton h-4 w-1/4"></span>
          @for (i of items(); track i) {
            <div class="flex gap-4"><span class="skeleton h-3 flex-1"></span><span class="skeleton h-3 w-20"></span><span class="skeleton h-3 w-16"></span></div>
          }
        </div>
      }
      @default {
        <div class="space-y-2">
          @for (i of items(); track i) { <span class="skeleton h-3" [style.width.%]="100 - (i % 3) * 15"></span> }
        </div>
      }
    }
  `,
})
export class Skeleton {
  variant = input<'lines' | 'tiles' | 'cards' | 'table'>('lines');
  count = input(4);
  items = computed(() => Array.from({ length: this.count() }, (_, i) => i));
}
