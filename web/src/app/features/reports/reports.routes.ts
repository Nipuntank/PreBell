import { Routes } from '@angular/router';

export const REPORTS_ROUTES: Routes = [
  {
    path: 'reports',
    loadComponent: () => import('./reports').then((m) => m.Reports),
    data: { nav: { label: 'Reports', icon: 'pi pi-file', order: 52, group: 'research' } },
  },
  { path: 'reports/:id', loadComponent: () => import('./report').then((m) => m.Report) },
  {
    path: 'weekly-report',
    loadComponent: () => import('./weekly-report').then((m) => m.WeeklyReport),
    data: { nav: { label: 'Weekly report', icon: 'pi pi-calendar', order: 33, group: 'research' } },
  },
];
