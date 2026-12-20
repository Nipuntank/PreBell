import { Routes } from '@angular/router';

export const AUDIT_ROUTES: Routes = [
  {
    path: 'activity',
    loadComponent: () => import('./activity-log').then((m) => m.ActivityLog),
    data: { nav: { label: 'Activity log', icon: 'pi pi-history', order: 68, group: 'more' } },
  },
];
