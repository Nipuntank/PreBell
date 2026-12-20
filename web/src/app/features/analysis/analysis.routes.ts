import { Routes } from '@angular/router';

export const ANALYSIS_ROUTES: Routes = [
  {
    path: 'analysis',
    loadComponent: () => import('./overview/analysis').then((m) => m.Analysis),
    data: { nav: { label: 'Analysis', icon: 'pi pi-chart-bar', order: 30, group: 'analysis' } },
  },
  {
    path: 'rebalance',
    loadComponent: () => import('./rebalance/rebalance').then((m) => m.Rebalance),
    data: { nav: { label: 'Rebalance', icon: 'pi pi-sliders-h', order: 31, group: 'analysis' } },
  },
  {
    path: 'screener',
    loadComponent: () => import('./screener/screener').then((m) => m.Screener),
    data: { nav: { label: 'Screener', icon: 'pi pi-filter', order: 32, group: 'analysis' } },
  },
];
