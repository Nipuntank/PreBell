import { Component } from '@angular/core';
import { RouterOutlet } from '@angular/router';
import { ConfirmDialog } from 'primeng/confirmdialog';
import { Toast } from 'primeng/toast';

/** Root: router outlet + the one global toast (NotifyService) and confirm dialog (ConfirmService). */
@Component({
  selector: 'app-root',
  imports: [RouterOutlet, Toast, ConfirmDialog],
  template: `
    <router-outlet />
    <p-toast position="top-right" [breakpoints]="{ '640px': { width: 'calc(100vw - 2rem)', right: '1rem', left: '1rem' } }" />
    <p-confirmdialog [style]="{ width: '28rem' }" [breakpoints]="{ '640px': '92vw' }" />
  `,
})
export class App {}
