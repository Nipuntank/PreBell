import { Routes } from '@angular/router';

export const ALERTS_ROUTES: Routes = [
  {
    path: 'alerts',
    loadComponent: () => import('./alerts').then((m) => m.Alerts),
    data: { nav: { label: 'Alerts', icon: 'pi pi-bell', order: 61, group: 'more' } },
  },
];
