import { Routes } from '@angular/router';

export const SETTINGS_ROUTES: Routes = [
  {
    path: 'settings',
    loadComponent: () => import('./settings').then((m) => m.Settings),
    data: { nav: { label: 'Settings', icon: 'pi pi-cog', order: 69, group: 'more' } },
  },
];
