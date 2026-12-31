import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import {
  AccountsClient,
  ROLE_NAMES,
  askForPassword,
  type GardenUser,
  type SignInOptions,
} from '../../core/auth/accounts';
import { hasMinimumPassword } from '../../core/auth/password';
import { SessionService } from '../../core/auth/session';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { AvatarPicker } from './avatar-picker';
import { UiReveal } from '../../ui/reveal';

const NO_PASSWORDS = { currentPassword: '', newPassword: '', confirm: '' };

@Component({
  selector: 'account-settings',
  imports: [UiReveal, AvatarPicker, DatePipe, FormsModule, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './account.html',
  styles: `
    .profile {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: var(--sp-4);
      padding: var(--sp-6) 0;
      border-bottom: 1px solid var(--border-decorative);
    }
    .profile > div:not(.actions) {
      flex: 1 1 200px;
      min-width: 0;
      overflow-wrap: anywhere;
    }
    .profile h3 {
      font-size: var(--fs-h3);
      line-height: var(--lh-h3);
    }
    .profile p {
      margin: 0;
    }
  `,
})
export class AccountSettings {
  private readonly api = inject(AccountsClient);
  protected readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly toasts = inject(UiToasts);
  protected readonly roles = ROLE_NAMES;
  readonly me = computed(() => this.session.info()?.user ?? null);
  readonly ssoName = signal('');
  readonly loaded = signal(false);
  readonly error = signal('');
  readonly formError = signal('');
  readonly busy = signal(false);
  readonly profileOpen = signal(false);
  readonly passwordOpen = signal(false);
  /** What the current password is being asked for. */
  readonly linking = signal<'connect' | 'disconnect' | null>(null);
  private readonly profileEntry = viewChild<UiEntryDialog>('profileEntry');
  private readonly passwordEntry = viewChild<UiEntryDialog>('passwordEntry');
  private readonly linkEntry = viewChild<UiEntryDialog>('linkEntry');
  protected readonly askForPassword = askForPassword;
  profile = { displayName: '', username: '', email: '', currentPassword: '' };
  passwords = { ...NO_PASSWORDS };
  linkPassword = '';

  constructor() {
    const status = inject(ActivatedRoute).snapshot.queryParamMap.get('oidc');
    if (status === 'linked') this.toasts.ok('Connected. You can now sign in that way too.');
    void this.load().then(() => {
      if (status === 'failed')
        this.error.set('Single sign-on could not be connected. Try again, or ask an admin.');
    });
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const [me, options] = await Promise.all([
        this.api.request<GardenUser>('me'),
        this.api.request<SignInOptions>('options'),
      ]);
      this.session.setUser(me);
      this.ssoName.set(options.oidcName);
      this.loaded.set(true);
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  private async run(work: () => Promise<void>, problem = this.formError): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    problem.set('');
    try {
      await work();
    } catch (e) {
      problem.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  editProfile(u: GardenUser): void {
    this.profile = {
      displayName: u.displayName,
      username: u.username,
      email: u.email,
      currentPassword: '',
    };
    this.formError.set('');
    this.profileOpen.set(true);
  }
  /** Who you are to others changes only with your password. */
  protected needsPassword(): boolean {
    const u = this.me();
    return (
      !!u?.hasPassword &&
      (this.profile.username.trim().toLowerCase() !== u.username ||
        this.profile.email.trim() !== u.email)
    );
  }
  saveProfile(): Promise<void> {
    return this.run(async () => {
      const username = this.profile.username.trim().toLowerCase();
      if (!this.profile.displayName.trim() || !/^[a-z0-9][a-z0-9_.-]{1,63}$/.test(username))
        throw new Error(
          'Enter a name, and a username of 2 to 64 letters, numbers, dots, dashes or underscores.',
        );
      if (this.needsPassword() && !this.profile.currentPassword)
        throw new Error('Enter your current password to change your username or email.');
      this.session.setUser(
        await this.api.request<GardenUser>('me', 'PUT', { ...this.profile, username }),
      );
      this.profile.currentPassword = '';
      this.profileEntry()?.markPristine();
      this.profileOpen.set(false);
      this.toasts.ok('Profile saved.');
    });
  }
  removePhoto(): Promise<void> {
    return this.run(async () => {
      this.session.setUser(await this.api.request<GardenUser>('me/avatar', 'DELETE'));
      this.toasts.ok('Photo removed.');
    }, this.error);
  }
  editPassword(): void {
    this.passwords = { ...NO_PASSWORDS };
    this.formError.set('');
    this.passwordOpen.set(true);
  }
  changePassword(): Promise<void> {
    return this.run(async () => {
      const { confirm, ...draft } = this.passwords;
      if (!hasMinimumPassword(draft.newPassword)) throw new Error('Use at least 10 characters.');
      if (draft.newPassword !== confirm) throw new Error('Your passwords do not match.');
      await this.api.request('password', 'POST', draft);
      await this.session.refresh();
      this.passwords = { ...NO_PASSWORDS };
      this.passwordEntry()?.markPristine();
      this.passwordOpen.set(false);
      this.toasts.ok('Password changed. Your other devices were signed out.');
    });
  }
  askLink(what: 'connect' | 'disconnect'): void {
    this.linkPassword = '';
    this.formError.set('');
    this.linking.set(what);
  }
  closeLink(): void {
    this.linking.set(null);
    this.linkPassword = '';
  }
  /** Both change how you get in, so both take your password. */
  confirmLink(): Promise<void> {
    return this.run(async () => {
      const connecting = this.linking() === 'connect';
      if (!this.linkPassword) throw new Error('Enter your current password.');
      const body = { currentPassword: this.linkPassword };
      if (connecting) {
        const { url } = await this.api.request<{ url: string }>('oidc/link', 'POST', body);
        this.linkEntry()?.markPristine();
        this.closeLink();
        window.location.assign(url);
        return;
      }
      await this.api.request('oidc/unlink', 'POST', body);
      this.linkEntry()?.markPristine();
      this.closeLink();
      this.toasts.ok('Disconnected. Sign in with your password from now on.');
      await this.load();
    });
  }
  async signOut(): Promise<void> {
    await this.session.logout();
    await this.router.navigateByUrl('/login');
  }
}
