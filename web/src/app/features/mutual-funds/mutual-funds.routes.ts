import { Routes } from '@angular/router';

export const MUTUAL_FUNDS_ROUTES: Routes = [
  {
    path: 'mutual-funds',
    loadComponent: () => import('./mutual-funds').then((m) => m.MutualFunds),
    data: { nav: { label: 'Mutual funds', icon: 'pi pi-wallet', order: 22, group: 'portfolio' } },
  },
  // Fund detail page (not in the menu; opened from search / lists).
  { path: 'fund/:code', loadComponent: () => import('./fund').then((m) => m.Fund) },
];
