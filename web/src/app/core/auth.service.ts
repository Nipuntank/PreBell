import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { computed, inject, Injectable, signal } from '@angular/core';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';
import { environment } from '../../environments/environment';

/**
 * Own auth (docs/auth.md). The session lives in an HttpOnly cookie the
 * browser sends with every API call (withCredentials); this service never sees or stores a token.
 * It only remembers WHO is signed in, in memory, from GET /auth/authenticate.
 */
export interface AuthUser {
  id: string;
  email: string;
  displayName: string;
}
export interface AuthProfile {
  displayName: string;
  riskLevel: string;
  timezone: string;
}
interface AuthenticateResponse {
  user: AuthUser;
  profile: AuthProfile | null;
}
interface OkResponse {
  ok: boolean;
  message: string;
}

export const UNAVAILABLE_MESSAGE = 'The server could not be reached. Please try again in a moment.';

/** The server's error text for a failed /auth call (never a stack or SQL: the API keeps those). */
export function authError(e: unknown): string {
  if (e instanceof HttpErrorResponse) {
    if (e.status === 0 || e.status === 503) return UNAVAILABLE_MESSAGE;
    if (typeof e.error?.error === 'string') return e.error.error;
  }
  return 'Something went wrong. Please try again.';
}

@Injectable({ providedIn: 'root' })
export class AuthService {
  private http = inject(HttpClient);
  private router = inject(Router);
  private base = environment.apiBase + '/auth';

  readonly user = signal<AuthUser | null>(null);
  readonly profile = signal<AuthProfile | null>(null);
  readonly signedIn = computed(() => this.user() !== null);
  /** True when the boot check could not reach a working server (503 / network): NOT a logout. */
  readonly unavailable = signal(false);
  private signingOut = false;

  /** App initializer: who am I? Renews an expired token server-side if the session is live. */
  async boot(): Promise<void> {
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        this.apply(await firstValueFrom(this.http.get<AuthenticateResponse>(`${this.base}/authenticate`)));
        this.unavailable.set(false);
        return;
      } catch (e) {
        if (e instanceof HttpErrorResponse && e.status === 401) {
          this.clearLocal();
          this.unavailable.set(false);
          return;
        }
        // 503 / network: the session may be fine; retry, never log out.
        this.unavailable.set(true);
        await new Promise((r) => setTimeout(r, 500 * (attempt + 1)));
      }
    }
  }

  async login(email: string, password: string): Promise<void> {
    await firstValueFrom(this.http.post<{ user: AuthUser }>(`${this.base}/login`, { email, password }));
    await this.boot();
  }

  requestSignupCode(email: string): Promise<OkResponse> {
    return firstValueFrom(this.http.post<OkResponse>(`${this.base}/signup/request-code`, { email }));
  }

  async completeSignup(email: string, code: string, password: string, name: string): Promise<void> {
    await firstValueFrom(this.http.post<{ user: AuthUser }>(`${this.base}/signup/complete`, { email, code, password, name }));
    await this.boot();
  }

  forgotPassword(email: string): Promise<OkResponse> {
    return firstValueFrom(this.http.post<OkResponse>(`${this.base}/password/forgot`, { email }));
  }

  /** Sets the new password; the server revokes every session of the user. */
  async resetPassword(email: string, code: string, password: string): Promise<OkResponse> {
    const r = await firstValueFrom(this.http.post<OkResponse>(`${this.base}/password/reset`, { email, code, password }));
    this.clearLocal();
    return r;
  }

  async logout(): Promise<void> {
    try {
      await firstValueFrom(this.http.post(`${this.base}/logout`, {}));
    } catch {
      // the cookie may already be gone; the local state is cleared either way
    }
    this.clearLocal();
    await this.router.navigateByUrl('/login');
  }

  /** The API answered 401: the session is over. Clear, tell the server, go to /login (once). */
  handleUnauthorized(): void {
    if (this.signingOut) return;
    this.signingOut = true;
    this.clearLocal();
    this.http.post(`${this.base}/logout`, {}).subscribe({ error: () => undefined });
    this.router.navigateByUrl('/login').finally(() => (this.signingOut = false));
  }

  private apply(r: AuthenticateResponse) {
    this.user.set(r.user);
    this.profile.set(r.profile);
  }

  private clearLocal() {
    this.user.set(null);
    this.profile.set(null);
  }
}
