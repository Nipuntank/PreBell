import { Routes } from '@angular/router';

/** Instrument detail page (not in the menu; opened from search / lists). :symbol = NSE symbol or index name. */
export const MARKET_ROUTES: Routes = [
  { path: 'company/:symbol', loadComponent: () => import('./company').then((m) => m.Company) },
];
