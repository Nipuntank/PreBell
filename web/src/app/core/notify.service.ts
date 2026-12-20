import { inject, Injectable } from '@angular/core';
import { MessageService } from 'primeng/api';
import { apiError } from './api.service';

/**
 * App-wide toasts (one themed <p-toast> in App, top-right). Use this for action feedback:
 * every create / update / delete / import / sync / settings save says what happened.
 * success + info close after 3.5 s, warn after 6 s, errors stay until closed.
 */
@Injectable({ providedIn: 'root' })
export class NotifyService {
  private ms = inject(MessageService);

  success(detail: string, summary = 'Done') { this.ms.add({ severity: 'success', summary, detail, life: 3500 }); }
  info(detail: string, summary = 'Info') { this.ms.add({ severity: 'info', summary, detail, life: 3500 }); }
  warn(detail: string, summary = 'Heads up') { this.ms.add({ severity: 'warn', summary, detail, life: 6000 }); }
  /** Errors stay until the user closes them. Pass an HttpErrorResponse (uses the API's {error}) or a string. */
  error(e: unknown, summary = 'Something went wrong') {
    const detail = typeof e === 'string' ? e : apiError(e);
    this.ms.add({ severity: 'error', summary, detail, sticky: true });
  }
  clear() { this.ms.clear(); }
}
