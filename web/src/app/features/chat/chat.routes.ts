import { Routes } from '@angular/router';

export const CHAT_ROUTES: Routes = [
  {
    path: 'chat',
    loadComponent: () => import('./chat').then((m) => m.Chat),
    data: { nav: { label: 'AI chat', icon: 'pi pi-comments', order: 51, group: 'research' } },
  },
];
