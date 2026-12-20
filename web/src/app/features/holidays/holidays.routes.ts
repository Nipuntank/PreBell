import { Routes } from '@angular/router';

export const HOLIDAYS_ROUTES: Routes = [
  {
    path: 'holidays',
    loadComponent: () => import('./holidays').then((m) => m.Holidays),
    data: { nav: { label: 'Holidays', icon: 'pi pi-calendar', order: 60, group: 'more' } },
  },
];
