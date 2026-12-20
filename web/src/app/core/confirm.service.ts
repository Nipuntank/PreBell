import { inject, Injectable } from '@angular/core';
import { ConfirmationService } from 'primeng/api';

export interface ConfirmOpts {
  header: string;
  /** Says exactly what will be removed or changed. */
  message: string;
  acceptLabel?: string;
  rejectLabel?: string;
  /** Red accept button + warning icon (default true: most confirms are deletes). */
  danger?: boolean;
  icon?: string;
}

/**
 * Themed confirm dialog (one <p-confirmdialog> in App). Never use window.confirm/alert.
 *   if (!(await this.confirm.ask({ header: 'Delete account', message: `Delete 'Manual' and its 1 holding?` }))) return;
 */
@Injectable({ providedIn: 'root' })
export class ConfirmService {
  private cs = inject(ConfirmationService);

  ask(o: ConfirmOpts): Promise<boolean> {
    const danger = o.danger ?? true;
    return new Promise((resolve) => {
      let done = false;
      const finish = (v: boolean) => { if (!done) { done = true; resolve(v); } };
      this.cs.confirm({
        header: o.header,
        message: o.message,
        icon: o.icon ?? (danger ? 'pi pi-exclamation-triangle' : 'pi pi-question-circle'),
        closeOnEscape: true,
        dismissableMask: true,
        defaultFocus: 'reject',
        acceptButtonProps: { label: o.acceptLabel ?? (danger ? 'Delete' : 'Confirm'), severity: danger ? 'danger' : undefined, icon: danger ? 'pi pi-trash' : 'pi pi-check' },
        rejectButtonProps: { label: o.rejectLabel ?? 'Cancel', severity: 'secondary', outlined: true },
        accept: () => finish(true),
        reject: () => finish(false),
      });
    });
  }
}
