import { Routes } from '@angular/router';

export const PORTFOLIO_ROUTES: Routes = [
  {
    path: 'portfolio',
    loadComponent: () => import('./overview').then((m) => m.PortfolioOverview),
    data: { nav: { label: 'Portfolio', icon: 'pi pi-chart-pie', order: 20, group: 'portfolio' } },
  },
  {
    path: 'holdings',
    loadComponent: () => import('./holdings').then((m) => m.Holdings),
    data: { nav: { label: 'Stocks', icon: 'pi pi-chart-line', order: 21, group: 'portfolio' } },
  },
  { path: 'holdings/:id', loadComponent: () => import('./holding-detail').then((m) => m.HoldingDetail) },
  {
    path: 'transactions',
    loadComponent: () => import('./transactions').then((m) => m.Transactions),
    data: { nav: { label: 'Transactions', icon: 'pi pi-history', order: 23, group: 'portfolio' } },
  },
  {
    path: 'add-portfolio',
    loadComponent: () => import('./add-portfolio').then((m) => m.AddPortfolio),
    data: { nav: { label: 'Add portfolio', icon: 'pi pi-plus-circle', order: 24, group: 'portfolio' } },
  },
  {
    // also the Angel One login redirect target (?auth_token=…&state=…)
    path: 'accounts',
    loadComponent: () => import('./accounts').then((m) => m.Accounts),
    data: { nav: { label: 'Accounts & brokers', icon: 'pi pi-building', order: 25, group: 'portfolio' } },
  },
];
