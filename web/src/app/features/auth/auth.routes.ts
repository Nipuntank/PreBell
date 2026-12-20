import { Routes } from '@angular/router';
import { guestGuard } from '../../core/auth.guard';

/** Sign-in screens (outside the shell; signed-in users are bounced to the app). */
export const AUTH_ROUTES: Routes = [
  { path: 'login', canActivate: [guestGuard], loadComponent: () => import('./login').then((m) => m.Login) },
  { path: 'signup', canActivate: [guestGuard], loadComponent: () => import('./signup').then((m) => m.Signup) },
  { path: 'forgot', canActivate: [guestGuard], loadComponent: () => import('./forgot').then((m) => m.Forgot) },
];
