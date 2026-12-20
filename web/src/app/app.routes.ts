import { Routes } from '@angular/router';
import { authGuard } from './core/auth.guard';
import { Shell } from './layout/shell';
import { ALERTS_ROUTES } from './features/alerts/alerts.routes';
import { ANALYSIS_ROUTES } from './features/analysis/analysis.routes';
import { AUDIT_ROUTES } from './features/audit/audit.routes';
import { AUTH_ROUTES } from './features/auth/auth.routes';
import { CHAT_ROUTES } from './features/chat/chat.routes';
import { CONFIGURATION_ROUTES } from './features/configuration/configuration.routes';
import { DASHBOARD_ROUTES } from './features/dashboard/dashboard.routes';
import { HOLIDAYS_ROUTES } from './features/holidays/holidays.routes';
import { MARKET_ROUTES } from './features/market/market.routes';
import { METALS_ROUTES } from './features/metals/metals.routes';
import { MUTUAL_FUNDS_ROUTES } from './features/mutual-funds/mutual-funds.routes';
import { NEWS_ROUTES } from './features/news/news.routes';
import { PORTFOLIO_ROUTES } from './features/portfolio/portfolio.routes';
import { REPORTS_ROUTES } from './features/reports/reports.routes';
import { REVIEW_LIST_ROUTES } from './features/review-list/review-list.routes';
import { SETTINGS_ROUTES } from './features/settings/settings.routes';

/**
 * Every module's routes are direct children of the Shell: the sidebar is built from their `data.nav`
 * (see layout/shell.ts), so they are spread in here rather than nested via loadChildren. Each screen
 * is still lazy (loadComponent).
 */
export const routes: Routes = [
  ...AUTH_ROUTES,
  {
    path: '',
    component: Shell,
    canActivate: [authGuard],
    children: [
      { path: '', pathMatch: 'full', redirectTo: 'dashboard' },
      ...DASHBOARD_ROUTES,
      ...MARKET_ROUTES,
      ...PORTFOLIO_ROUTES,
      ...MUTUAL_FUNDS_ROUTES,
      ...METALS_ROUTES,
      ...HOLIDAYS_ROUTES,
      ...REVIEW_LIST_ROUTES,
      ...NEWS_ROUTES,
      ...ALERTS_ROUTES,
      ...CHAT_ROUTES,
      ...REPORTS_ROUTES,
      ...ANALYSIS_ROUTES,
      ...AUDIT_ROUTES,
      ...SETTINGS_ROUTES,
      ...CONFIGURATION_ROUTES,
    ],
  },
  { path: '**', redirectTo: '' },
];
