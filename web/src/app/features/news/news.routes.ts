import { Routes } from '@angular/router';

/** `<app-instrument-news [symbol]>` (./instrument-news.ts) is used on the company page. */
export const NEWS_ROUTES: Routes = [
  {
    path: 'news',
    loadComponent: () => import('./news').then((m) => m.News),
    data: { nav: { label: 'News', icon: 'pi pi-megaphone', order: 42, group: 'research' } },
  },
  {
    path: 'news/scorecard',
    loadComponent: () => import('./scorecard').then((m) => m.ImpactScorecard),
    data: { nav: { label: 'Impact scorecard', icon: 'pi pi-check-circle', order: 43, group: 'research' } },
  },
  { path: 'news/impact/:id', loadComponent: () => import('./impact').then((m) => m.ImpactDetail) },
];
