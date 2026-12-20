import { provideHttpClient, withInterceptors } from '@angular/common/http';
import {
  ApplicationConfig,
  inject,
  provideAppInitializer,
  provideBrowserGlobalErrorListeners,
  provideZoneChangeDetection,
} from '@angular/core';
import { provideAnimationsAsync } from '@angular/platform-browser/animations/async';
import { provideRouter, Router, withComponentInputBinding, withViewTransitions } from '@angular/router';
import { ConfirmationService, MessageService } from 'primeng/api';
import { providePrimeNG } from 'primeng/config';
import { apiAuthInterceptor } from './core/api.interceptor';
import { AuthService } from './core/auth.service';
import { ThemeService } from './core/theme.service';
import { PRIMENG_THEME } from '../styles/theme/primeng-preset';
import { routes } from './app.routes';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideZoneChangeDetection({ eventCoalescing: true }),
    // View Transitions: short cross-fade/slide of the page (styles/theme/motion.css; CSS turns it off
    // on reduced motion). Skipped when only query params / fragment change (tabs, filters).
    provideRouter(
      routes,
      withComponentInputBinding(),
      withViewTransitions({
        skipInitialTransition: true,
        onViewTransitionCreated: ({ transition }) => {
          const router = inject(Router);
          const target = router.currentNavigation()?.finalUrl;
          const same = { paths: 'exact', matrixParams: 'exact', fragment: 'ignored', queryParams: 'ignored' } as const;
          if (target && router.isActive(target, same)) transition.skipTransition();
        },
      }),
    ),
    provideHttpClient(withInterceptors([apiAuthInterceptor])),
    // Theme first (writes html[data-theme] and follows the OS on 'system').
    provideAppInitializer(() => void inject(ThemeService)),
    // Boot check: GET /auth/authenticate (cookie) before the first route is resolved.
    provideAppInitializer(() => inject(AuthService).boot()),
    provideAnimationsAsync(),
    providePrimeNG({ theme: PRIMENG_THEME }),
    // One global <p-toast> + <p-confirmdialog> in App (core/notify.service.ts, core/confirm.service.ts).
    MessageService,
    ConfirmationService,
  ],
};
