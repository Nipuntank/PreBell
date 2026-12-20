import { Component, input } from '@angular/core';
/** Page header: title + small muted subtitle + optional actions. The global search lives in the shell (every page). */
@Component({
  selector: 'app-page-header',
  template: `
    <div class="flex flex-wrap items-end justify-between gap-x-4 gap-y-2 mb-5 fade-up">
      <div class="min-w-0">
        <h1 class="text-2xl font-bold tracking-tight text-text">{{ title() }}</h1>
        @if (subtitle()) { <p class="page-sub">{{ subtitle() }}</p> }
      </div>
      <ng-content />
    </div>
  `,
})
export class PageHeader {
  title = input.required<string>();
  subtitle = input('');
}
