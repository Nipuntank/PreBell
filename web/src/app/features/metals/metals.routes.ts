import { Routes } from '@angular/router';

export const METALS_ROUTES: Routes = [
  {
    path: 'metals',
    loadComponent: () => import('./metals').then((m) => m.Metals),
    data: { nav: { label: 'Gold & silver', icon: 'pi pi-circle', order: 50, group: 'research' } },
  },
];
