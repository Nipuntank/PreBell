import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { authError, AuthService } from '../../core/auth.service';
import { NotifyService } from '../../core/notify.service';
import { AuthAlert, AuthNote } from './auth-alert';
import { AuthCard } from './auth-card';
import { Autofocus } from './autofocus';
import { PasswordField } from './password-field';

@Component({
  selector: 'app-login',
  imports: [FormsModule, RouterLink, AuthCard, AuthAlert, AuthNote, Autofocus, PasswordField],
  template: `
    <app-auth-card heading="Welcome back" subtitle="Sign in with your email and password.">
      @if (info()) { <app-auth-note>{{ info() }}</app-auth-note> }
      <form (ngSubmit)="submit()" class="flex flex-col gap-4" [attr.aria-busy]="busy()">
        <div>
          <label class="block text-sm font-semibold mb-1.5" for="email">Email</label>
          <div class="relative">
            <i class="pi pi-envelope absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm pointer-events-none" aria-hidden="true"></i>
            <input appAutofocus class="input w-full h-10 pl-9 text-sm" id="email" type="email" name="email" [(ngModel)]="email" required
                   autocomplete="username" placeholder="you@example.com" />
          </div>
        </div>
        <div>
          <div class="flex items-baseline justify-between mb-1.5">
            <label class="text-sm font-semibold" for="password">Password</label>
            <a routerLink="/forgot" class="link text-xs">Forgot password?</a>
          </div>
          <app-password-field inputId="password" name="password" [(ngModel)]="password" autocomplete="current-password" />
        </div>
        <button type="submit" class="btn w-full h-10 mt-1" [disabled]="busy()">
          @if (busy()) { <i class="pi pi-spin pi-spinner" aria-hidden="true"></i> Signing in… } @else { Sign in <i class="pi pi-arrow-right text-xs" aria-hidden="true"></i> }
        </button>
      </form>
      <app-auth-alert [message]="error()" [tick]="tick()" />
      <p class="mt-6 pt-5 border-t border-divider text-sm text-text-muted">
        First time? <a routerLink="/signup" class="link">Set up your account</a>
      </p>
    </app-auth-card>
  `,
})
export class Login {
  private auth = inject(AuthService);
  private router = inject(Router);
  private route = inject(ActivatedRoute);
  private notify = inject(NotifyService);
  email = this.route.snapshot.queryParamMap.get('email') ?? '';
  password = '';
  busy = signal(false);
  error = signal<string | null>(null);
  tick = signal(0);
  info = signal<string | null>(this.route.snapshot.queryParamMap.get('reset') ? 'Password updated. Sign in with your new password.' : null);

  async submit() {
    if (!this.email.trim() || !this.password) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.auth.login(this.email.trim().toLowerCase(), this.password);
      const who = this.auth.profile()?.displayName || this.auth.user()?.displayName || this.auth.user()?.email || '';
      this.notify.success(who ? `Signed in as ${who}` : 'Signed in', 'Welcome back');
      const next = this.route.snapshot.queryParamMap.get('next');
      await this.router.navigateByUrl(next && next.startsWith('/') && !next.startsWith('//') ? next : '/');
    } catch (e) {
      this.error.set(authError(e));
      this.tick.update((t) => t + 1);
    } finally {
      this.busy.set(false);
    }
  }
}
