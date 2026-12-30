import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { AccountsClient, type InviteOffer, type SignInOptions } from '../../core/auth/accounts';
import { hasMinimumPassword } from '../../core/auth/password';
import { SessionService } from '../../core/auth/session';
import { UiIcon } from '../../ui/icon';
import { UiReveal } from '../../ui/reveal';

/** Where an invite link leads: who asked, what you would join, and an account.
 * The secret part of the link follows the #, so no server log ever holds it. */
@Component({
  selector: 'invite-page',
  imports: [UiReveal, FormsModule, RouterLink, UiIcon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './auth.css',
  template: `<div class="registration-page">
    <main class="setup-card" aria-labelledby="invite-h">
      <div class="registration-brand">
        <span class="brand-mark" aria-hidden="true"><ui-icon name="sprout" [size]="22" /></span
        ><span>Canopy</span>
      </div>
      <header class="registration-heading">
        <h1 id="invite-h">{{ offer() ? 'You’re invited' : 'Your invite' }}</h1>
        @if (offer(); as o) {
          <p>
            {{ o.invitedBy }} invited you to help with <strong>{{ o.gardenName }}</strong> as
            {{ o.role === 'ADMIN' ? 'an admin' : 'a user' }}.
          </p>
        }
      </header>
      @if (offer() && signedInAs(); as name) {
        <p>You are signed in as {{ name }}. Sign out to use this invite for a new account.</p>
        <div class="actions">
          <button type="button" class="btn btn-primary" (click)="signOut()">Sign out</button>
          <a class="btn" routerLink="/">Go to your garden</a>
        </div>
      } @else if (offer()) {
        <form class="form" (ngSubmit)="join()">
          @if (ssoName()) {
            <button type="button" class="btn" [disabled]="busy()" (click)="useSSO()">
              Continue with {{ ssoName() }}
            </button>
            <p class="field-hint">Or choose a username and password:</p>
          }
          <label for="invite-name"
            >Your name<input
              id="invite-name"
              class="input"
              name="displayName"
              autocomplete="name"
              maxlength="160"
              required
              [(ngModel)]="draft.displayName"
              [disabled]="busy()"
          /></label>
          <label for="invite-username"
            >Username<input
              id="invite-username"
              class="input"
              name="username"
              autocomplete="username"
              autocapitalize="none"
              spellcheck="false"
              required
              [(ngModel)]="draft.username"
              [disabled]="busy()"
          /></label>
          <p class="field-hint">Letters, numbers, dots, dashes or underscores.</p>
          <label for="invite-password"
            >Password<input
              id="invite-password"
              class="input"
              type="password"
              name="password"
              autocomplete="new-password"
              required
              [(ngModel)]="draft.password"
              [disabled]="busy()"
          /></label>
          <p class="field-hint">At least 10 characters.</p>
          @if (error()) {
            <p class="field-error" role="alert">{{ error() }}</p>
          }
          <button class="btn btn-primary create-account" type="submit" [disabled]="busy()">
            {{ busy() ? 'Joining…' : 'Join the garden' }}
          </button>
        </form>
      } @else if (error()) {
        <p class="field-error" role="alert">{{ error() }}</p>
      } @else {
        <p class="caption" role="status">Checking your invite…</p>
      }
      @if (!signedInAs()) {
        <p class="registration-footer">
          Already have an account? <a routerLink="/login">Sign in</a>
        </p>
      } @else if (error()) {
        <p class="registration-footer"><a routerLink="/">Go to your garden</a></p>
      }
    </main>
  </div>`,
})
export class InvitePage {
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly token = inject(ActivatedRoute).snapshot.fragment ?? '';
  readonly offer = signal<InviteOffer | null>(null);
  readonly ssoName = signal('');
  readonly signedInAs = signal('');
  readonly error = signal('');
  readonly busy = signal(false);
  draft = { displayName: '', username: '', password: '' };

  constructor() {
    void this.check();
  }
  private async check(): Promise<void> {
    if (this.session.state() === 'unknown') await this.session.refresh();
    if (this.session.state() === 'authed') {
      this.signedInAs.set(this.session.info()?.user?.displayName ?? 'someone else');
    }
    try {
      const [offer, options] = await Promise.all([
        this.api.request<InviteOffer>('invite', 'POST', { token: this.token }),
        this.api.request<SignInOptions>('options'),
      ]);
      this.offer.set(offer);
      this.ssoName.set(options.oidcName);
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  async signOut(): Promise<void> {
    await this.session.logout();
    this.signedInAs.set('');
    await this.check();
  }
  private async run(work: () => Promise<void>): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      await work();
    } catch (e) {
      this.error.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  useSSO(): Promise<void> {
    return this.run(async () => {
      const { url } = await this.api.request<{ url: string }>('invite/oidc', 'POST', {
        token: this.token,
      });
      window.location.assign(url);
    });
  }
  join(): Promise<void> {
    return this.run(async () => {
      const username = this.draft.username.trim().toLowerCase();
      if (!/^[a-z0-9][a-z0-9_.-]{1,63}$/.test(username))
        throw new Error('Use 2 to 64 letters, numbers, dots, dashes or underscores as a username.');
      if (!hasMinimumPassword(this.draft.password))
        throw new Error('Use a password of at least 10 characters.');
      await this.api.request('invite/accept', 'POST', {
        ...this.draft,
        username,
        token: this.token,
      });
      this.draft.password = '';
      if ((await this.session.refresh()) !== 'authed')
        throw new Error('Your account was created. Sign in to continue.');
      await this.router.navigateByUrl('/');
    });
  }
}
