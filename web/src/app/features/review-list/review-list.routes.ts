import { Routes } from '@angular/router';

/** The URL stays /starred (bookmarks and links from alerts point at it). */
export const REVIEW_LIST_ROUTES: Routes = [
  {
    path: 'starred',
    loadComponent: () => import('./review-list').then((m) => m.ReviewList),
    data: { nav: { label: 'Review list', icon: 'pi pi-list-check', order: 40, group: 'research' } },
  },
];
