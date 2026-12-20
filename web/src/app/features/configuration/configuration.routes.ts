import { Routes } from '@angular/router';

export const CONFIGURATION_ROUTES: Routes = [
  {
    path: 'configuration',
    loadComponent: () => import('./configuration').then((m) => m.Configuration),
    data: { nav: { label: 'Configuration', icon: 'pi pi-sliders-v', order: 70, group: 'more' } },
  },
];
