import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { inject } from '@angular/core';
import { catchError, throwError } from 'rxjs';
import { environment } from '../../environments/environment';
import { AuthService, UNAVAILABLE_MESSAGE } from './auth.service';
import { NoticeService } from './notice.service';

/**
 * Every Go API request carries the HttpOnly session cookie (withCredentials). There is no
 * Authorization header and no token in JS.
 *  - 401 from /api/*: the session is over → clear user state, POST /auth/logout, go to /login.
 *  - 503: the server could not CHECK the session (e.g. database busy) → a message, never a logout.
 * /auth/* calls handle their own errors (a 401 from /auth/login is a wrong password, not a logout).
 */
export const apiAuthInterceptor: HttpInterceptorFn = (req, next) => {
  if (!req.url.startsWith(environment.apiBase)) return next(req);
  const auth = inject(AuthService);
  const notice = inject(NoticeService);
  const isAuthCall = req.url.startsWith(environment.apiBase + '/auth/');

  return next(req.clone({ withCredentials: true })).pipe(
    catchError((err: unknown) => {
      if (err instanceof HttpErrorResponse && !isAuthCall) {
        if (err.status === 401) auth.handleUnauthorized();
        else if (err.status === 503) notice.show(UNAVAILABLE_MESSAGE);
      }
      return throwError(() => err);
    }),
  );
};
