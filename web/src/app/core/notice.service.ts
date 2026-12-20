import { inject, Injectable } from '@angular/core';
import { MessageService } from 'primeng/api';

/** A one-line app-wide warning (e.g. "server busy" on a 503). Shown as a warn toast (see NotifyService). */
@Injectable({ providedIn: 'root' })
export class NoticeService {
  private ms = inject(MessageService);

  show(text: string, ms = 6000) {
    this.ms.add({ severity: 'warn', summary: 'Heads up', detail: text, life: ms });
  }

  clear() { this.ms.clear(); }
}
