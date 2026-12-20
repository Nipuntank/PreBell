import { Component, input } from '@angular/core';

/** Inline auth error. `tick` changes on every new error so the gentle .shake replays even for the same text. */
@Component({
  selector: 'app-auth-alert',
  template: `
    @if (message(); as m) {
      @for (k of [tick()]; track k) {
        <p role="alert" class="shake mt-4 flex items-start gap-2 rounded-control border border-loss/30 bg-loss-soft text-loss text-sm px-3 py-2">
          <i class="pi pi-exclamation-circle mt-0.5"></i><span>{{ m }}</span>
        </p>
      }
    }
  `,
})
export class AuthAlert {
  message = input<string | null>(null);
  tick = input(0);
}

/** Positive / informational notice (teal secondary, not P&L colours). */
@Component({
  selector: 'app-auth-note',
  template: `
    <p role="status" class="mb-4 flex items-start gap-2 rounded-control bg-secondary-soft text-secondary text-sm font-semibold px-3 py-2">
      <i class="pi pi-check-circle mt-0.5"></i><span><ng-content /></span>
    </p>
  `,
})
export class AuthNote {}
