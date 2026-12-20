import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { AuthService } from './auth.service';
import { NoticeService } from './notice.service';

/** Signed-in pages. The boot check (APP_INITIALIZER) has already run. */
export const authGuard: CanActivateFn = (_route, state) => {
  const auth = inject(AuthService);
  const router = inject(Router);
  if (auth.signedIn()) return true;
  if (auth.unavailable()) inject(NoticeService).show('The server could not be reached, so your session could not be checked.');
  return router.createUrlTree(['/login'], state.url && state.url !== '/' ? { queryParams: { next: state.url } } : {});
};

/** Login / sign-up / reset pages: a signed-in user goes to the app instead. */
export const guestGuard: CanActivateFn = () => {
  const auth = inject(AuthService);
  return auth.signedIn() ? inject(Router).createUrlTree(['/']) : true;
};
