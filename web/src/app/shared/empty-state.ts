import { Component, input } from '@angular/core';

/**
 * Empty state: icon chip, title, one line of help and an optional action (projected).
 *   <app-empty-state icon="pi pi-wallet" title="No holdings yet" text="Import a statement or add a stock.">
 *     <a routerLink="/add-portfolio" class="btn btn-sm"><i class="pi pi-plus"></i>Add portfolio</a>
 *   </app-empty-state>
 */
@Component({
  selector: 'app-empty-state',
  host: { class: 'block' },
  template: `
    <div class="flex flex-col items-center text-center gap-2 py-10 px-4">
      <span class="chip-icon !w-11 !h-11 !text-lg"><i [class]="icon()"></i></span>
      <div class="font-semibold text-text">{{ title() }}</div>
      @if (text()) { <p class="text-sm text-text-muted max-w-md">{{ text() }}</p> }
      <div class="flex flex-wrap justify-center gap-2 mt-1"><ng-content /></div>
    </div>
  `,
})
export class EmptyState {
  icon = input('pi pi-inbox');
  title = input.required<string>();
  text = input('');
}
