import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { authError, AuthService } from '../../core/auth.service';
import { NotifyService } from '../../core/notify.service';
import { AuthAlert, AuthNote } from './auth-alert';
import { AuthCard } from './auth-card';
import { Autofocus } from './autofocus';
import { CodeInput } from './code-input';
import { PasswordField } from './password-field';

export const MIN_PASSWORD = 10;

/** Invite-only: request a code by email, then code + name + password creates the account and signs in. */
@Component({
  selector: 'app-signup',
  imports: [FormsModule, RouterLink, AuthCard, AuthAlert, AuthNote, Autofocus, CodeInput, PasswordField],
  template: `
    <app-auth-card [heading]="step() === 'email' ? 'Set up your account' : 'Check your email'"
                   subtitle="PreBell is invite-only. We'll email you a 6-digit code.">
      @if (step() === 'email') {
        <form (ngSubmit)="send()" class="flex flex-col gap-4" [attr.aria-busy]="busy()">
          <div>
            <label class="block text-sm font-semibold mb-1.5" for="email">Email</label>
            <div class="relative">
              <i class="pi pi-envelope absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm pointer-events-none" aria-hidden="true"></i>
              <input appAutofocus class="input w-full h-10 pl-9 text-sm" id="email" type="email" name="email" [(ngModel)]="email" required
                     autocomplete="email" placeholder="you@example.com" />
            </div>
          </div>
          <button type="submit" class="btn w-full h-10 mt-1" [disabled]="busy()">
            @if (busy()) { <i class="pi pi-spin pi-spinner" aria-hidden="true"></i> Sending… } @else { <i class="pi pi-envelope text-xs" aria-hidden="true"></i> Email me a code }
          </button>
        </form>
      } @else {
        <app-auth-note>{{ sent() }}</app-auth-note>
        <form (ngSubmit)="complete()" class="flex flex-col gap-4" [attr.aria-busy]="busy()">
          <div>
            <label class="block text-sm font-semibold mb-1.5" for="code">6-digit code</label>
            <app-code-input inputId="code" name="code" [(ngModel)]="code" [autofocus]="true" />
          </div>
          <div>
            <label class="block text-sm font-semibold mb-1.5" for="name">Your name</label>
            <div class="relative">
              <i class="pi pi-user absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm pointer-events-none" aria-hidden="true"></i>
              <input class="input w-full h-10 pl-9 text-sm" id="name" name="name" [(ngModel)]="name" required maxlength="100" autocomplete="name" />
            </div>
          </div>
          <div>
            <label class="block text-sm font-semibold mb-1.5" for="password">Password</label>
            <app-password-field inputId="password" name="password" [(ngModel)]="password" autocomplete="new-password" />
            <p class="mt-1.5 text-xs flex items-center gap-1.5" [class.text-secondary]="password.length >= min" [class.text-text-muted]="password.length < min">
              <i class="pi text-[11px]" [class.pi-check-circle]="password.length >= min" [class.pi-circle]="password.length < min"></i>
              At least {{ min }} characters
            </p>
          </div>
          <div>
            <label class="block text-sm font-semibold mb-1.5" for="confirm">Confirm password</label>
            <app-password-field inputId="confirm" name="confirm" [(ngModel)]="confirm" autocomplete="new-password" />
          </div>
          <button type="submit" class="btn w-full h-10 mt-1" [disabled]="busy()">
            @if (busy()) { <i class="pi pi-spin pi-spinner" aria-hidden="true"></i> Creating account… } @else { Create account <i class="pi pi-arrow-right text-xs" aria-hidden="true"></i> }
          </button>
          <button type="button" class="text-sm text-text-muted hover:text-text underline" (click)="step.set('email')">Use a different email / resend</button>
        </form>
      }
      <app-auth-alert [message]="error()" [tick]="tick()" />
      <p class="mt-6 pt-5 border-t border-divider text-sm text-text-muted">
        Already set up? <a routerLink="/login" class="link">Back to sign in</a>
      </p>
    </app-auth-card>
  `,
})
export class Signup {
  private auth = inject(AuthService);
  private router = inject(Router);
  private notify = inject(NotifyService);
  readonly min = MIN_PASSWORD;
  email = '';
  code = '';
  name = '';
  password = '';
  confirm = '';
  step = signal<'email' | 'code'>('email');
  sent = signal('');
  busy = signal(false);
  error = signal<string | null>(null);
  tick = signal(0);

  async send() {
    const email = this.email.trim().toLowerCase();
    if (!email) return;
    await this.run(async () => {
      const r = await this.auth.requestSignupCode(email);
      this.sent.set(`${r.message} Check ${email}.`);
      this.step.set('code');
    });
  }

  async complete() {
    if (this.password.length < MIN_PASSWORD) return this.fail(`Password must be at least ${MIN_PASSWORD} characters.`);
    if (this.password !== this.confirm) return this.fail('The passwords do not match.');
    await this.run(async () => {
      await this.auth.completeSignup(this.email.trim().toLowerCase(), this.code.trim(), this.password, this.name.trim());
      this.notify.success(`Account created. Signed in as ${this.name.trim() || this.email.trim().toLowerCase()}`, 'Welcome to PreBell');
      await this.router.navigateByUrl('/');
    });
  }

  private fail(msg: string) {
    this.error.set(msg);
    this.tick.update((t) => t + 1);
  }

  private async run(fn: () => Promise<void>) {
    this.busy.set(true);
    this.error.set(null);
    try {
      await fn();
    } catch (e) {
      this.fail(authError(e));
    } finally {
      this.busy.set(false);
    }
  }
}
