import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { AccountsClient, type ConnectOffer } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { UiIcon } from '../../ui/icon';
import { UiReveal } from '../../ui/reveal';

/** Where a first single sign-on lands when its username already has an account
 * here. The account's password connects the two; the server holds the rest. */
@Component({
  selector: 'connect-account-page',
  imports: [UiReveal, FormsModule, RouterLink, UiIcon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './auth.css',
  styles: `
    .registration-heading p {
      overflow-wrap: anywhere;
    }
  `,
  template: `<div class="registration-page">
    <main class="setup-card" aria-labelledby="connect-h">
      <div class="registration-brand">
        <span class="brand-mark" aria-hidden="true"><ui-icon name="sprout" [size]="22" /></span
        ><span>Canopy</span>
      </div>
      <header class="registration-heading">
        <h1 id="connect-h">Connect your account</h1>
        @if (offer(); as o) {
          <p>
            An account named <strong>{{ o.username }}</strong> already exists. Enter its password to
            connect it.
          </p>
        }
      </header>
      @if (offer(); as o) {
        <form class="form" (ngSubmit)="connect()">
          <input type="text" autocomplete="username" [value]="o.username" readonly hidden />
          <label for="connect-password"
            >Password<input
              id="connect-password"
              class="input"
              type="password"
              name="password"
              autocomplete="current-password"
              required
              [(ngModel)]="password"
              [disabled]="busy()"
          /></label>
          <p class="field-hint">Next time, {{ o.provider }} signs you in without it.</p>
          @if (error()) {
            <p class="field-error" role="alert">{{ error() }}</p>
          }
          <button class="btn btn-primary create-account" type="submit" [disabled]="busy()">
            {{ busy() ? 'Connecting…' : 'Connect and sign in' }}
          </button>
          <button class="btn create-account" type="button" [disabled]="busy()" (click)="cancel()">
            Cancel
          </button>
        </form>
        <p class="registration-footer">Not your account, or forgot its password? Ask an admin.</p>
      } @else if (error()) {
        <p class="field-error" role="alert">{{ error() }}</p>
        <p class="registration-footer"><a routerLink="/login">Back to sign in</a></p>
      } @else {
        <p class="caption" role="status">Checking your sign-in…</p>
      }
    </main>
  </div>`,
})
export class ConnectAccountPage {
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  readonly offer = signal<ConnectOffer | null>(null);
  readonly error = signal('');
  readonly busy = signal(false);
  password = '';

  constructor() {
    void this.load();
  }
  private async load(): Promise<void> {
    try {
      this.offer.set(await this.api.request<ConnectOffer>('oidc/connect'));
    } catch (e) {
      this.offer.set(null);
      this.error.set((e as Error).message);
    }
  }
  async connect(): Promise<void> {
    if (this.busy()) return;
    if (!this.password) {
      this.error.set('Enter the password of that account.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.api.request('oidc/connect', 'POST', { password: this.password });
    } catch (e) {
      this.error.set((e as Error).message);
      // A mistyped password can be tried again; an offer that is over cannot.
      await this.load();
      this.password = '';
      this.busy.set(false);
      return;
    }
    this.password = '';
    // Connected. If the session cannot be read yet, the sign-in page takes over.
    await this.session.refresh();
    await this.router.navigateByUrl('/');
    this.busy.set(false);
  }
  /** Leaves even when the server cannot be told: the offer then runs out by itself. */
  async cancel(): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    await this.api.request('oidc/connect', 'DELETE').catch(() => undefined);
    await this.router.navigateByUrl('/login');
  }
}
