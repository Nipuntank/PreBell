import { Routes } from '@angular/router';

export const DASHBOARD_ROUTES: Routes = [
  {
    path: 'dashboard',
    loadComponent: () => import('./dashboard').then((m) => m.Dashboard),
    data: { nav: { label: 'Dashboard', icon: 'pi pi-home', order: 10 } },
  },
];
