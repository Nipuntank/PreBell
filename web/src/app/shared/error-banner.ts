import { Component, input } from '@angular/core';

/**
 * Persistent page / panel error (`.banner-error`, role="alert"). Renders nothing while `message` is empty,
 * so it can sit in the template unconditionally. Spacing goes on the host.
 *   <app-error-banner class="mb-4" [message]="error()" />
 * Projected content (e.g. a Retry button) goes after the message.
 */
@Component({
  selector: 'app-error-banner',
  host: { '[class.block]': '!!message()', '[class.hidden]': '!message()' },
  template: `
    @if (message()) {
      <div class="banner-error" role="alert">
        <i class="pi pi-exclamation-triangle" aria-hidden="true"></i><span>{{ message() }}<ng-content /></span>
      </div>
    }
  `,
})
export class ErrorBanner {
  message = input<string | null | undefined>('');
}
