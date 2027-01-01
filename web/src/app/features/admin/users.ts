import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Injector,
  afterNextRender,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import {
  AccountsClient,
  ROLE_NAMES,
  type GardenUser,
  type ProviderConnection,
  type UserDraft,
} from '../../core/auth/accounts';
import { ConnectionsTable } from '../../core/auth/connections-table';
import { hasMinimumPassword } from '../../core/auth/password';
import { OwnPassword, ownPasswordProblem } from './own-password';
import { SessionService } from '../../core/auth/session';
import { refocus } from '../../ui/a11y';
import { UiAvatar } from '../../ui/avatar';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiToasts } from '../../ui/toast';
import { UiReveal } from '../../ui/reveal';

const BLANK: UserDraft = {
  username: '',
  displayName: '',
  email: '',
  role: 'MEMBER',
  disabled: false,
  password: '',
  instanceAdmin: false,
  currentPassword: '',
};

/** Every account on this Canopy. Garden admins change roles and invite from
 * Settings; names, passwords and instance access are changed here. */
@Component({
  selector: 'admin-users',
  imports: [
    ConnectionsTable,
    OwnPassword,
    UiReveal,
    DatePipe,
    FormsModule,
    RouterLink,
    UiAvatar,
    UiConfirm,
    UiEntryDialog,
    UiIcon,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './users.html',
  styles: `
    .tag {
      flex: none;
    }
    .sso {
      padding-top: var(--sp-3);
      border-top: 1px solid var(--border-decorative);
    }
    .sso h3 {
      margin: 0;
      font-size: var(--fs-small);
      line-height: var(--lh-small);
    }
    .sso p {
      margin: 0;
      color: var(--text-muted);
      font-size: var(--fs-caption);
      line-height: var(--lh-caption);
    }
    .remove {
      margin-right: auto;
      color: var(--danger);
    }
  `,
})
export class AdminUsers {
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly toasts = inject(UiToasts);
  private readonly injector = inject(Injector);
  private readonly heading = viewChild<ElementRef<HTMLElement>>('heading');
  private readonly entry = viewChild<UiEntryDialog>('entry');
  protected readonly roles = ROLE_NAMES;
  protected readonly me = computed(() => this.session.info()?.user);
  readonly users = signal<GardenUser[] | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly busy = signal(false);
  readonly open = signal(false);
  readonly editing = signal<GardenUser | null>(null);
  readonly deleting = signal<GardenUser | null>(null);
  /** Asked over the form, which keeps what was typed. */
  readonly disconnecting = signal<{ user: GardenUser; from: ProviderConnection } | null>(null);
  readonly disconnectError = signal('');
  draft: UserDraft = { ...BLANK };

  constructor() {
    void this.load();
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      this.users.set(await this.api.request<GardenUser[]>('users'));
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  edit(user: GardenUser | null): void {
    this.formError.set('');
    this.editing.set(user);
    this.draft = user
      ? {
          username: user.username,
          displayName: user.displayName,
          email: user.email,
          role: user.role,
          disabled: user.disabled,
          password: '',
          instanceAdmin: user.instanceAdmin,
          currentPassword: '',
        }
      : { ...BLANK };
    this.open.set(true);
  }
  /** Making an instance admin or replacing a password takes your own password.
   * The server decides; this only asks for it in time. */
  protected needsConfirming(): boolean {
    const u = this.editing();
    return (this.draft.instanceAdmin && !u?.instanceAdmin) || (!!u && !!this.draft.password);
  }
  protected accessChanged(): boolean {
    const u = this.editing();
    return (
      !!u &&
      u.id !== this.me()?.id &&
      (u.role !== this.draft.role || u.instanceAdmin !== this.draft.instanceAdmin)
    );
  }
  close(): void {
    this.open.set(false);
    this.draft.password = '';
    this.draft.currentPassword = '';
  }
  async save(): Promise<void> {
    if (this.busy()) return;
    const user = this.editing();
    this.formError.set('');
    this.draft.username = this.draft.username.trim().toLowerCase();
    if (!/^[a-z0-9][a-z0-9_.-]{1,63}$/.test(this.draft.username)) {
      this.formError.set(
        'Enter a username of 2 to 64 letters, numbers, dots, dashes or underscores.',
      );
      return;
    }
    if ((!user || this.draft.password) && !hasMinimumPassword(this.draft.password)) {
      this.formError.set('Use a password of at least 10 characters.');
      return;
    }
    const confirming = this.needsConfirming();
    const problem = confirming && ownPasswordProblem(this.me(), this.draft.currentPassword);
    if (problem) {
      this.formError.set(problem);
      return;
    }
    if (!confirming) this.draft.currentPassword = '';
    // Only usernames are shown. The server still wants a name.
    this.draft.displayName ||= this.draft.username;
    this.busy.set(true);
    try {
      await this.api.request(
        user ? 'users/' + user.id : 'users',
        user ? 'PUT' : 'POST',
        this.draft,
      );
      this.entry()?.markPristine();
      this.close();
      this.toasts.ok(user ? 'User saved.' : 'User added. Share the username and password safely.');
      await this.settle(user);
    } catch (e) {
      this.formError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  /** Changing your own access can sign you out or take this page away. */
  private async settle(changed: GardenUser | null): Promise<void> {
    if (changed?.id === this.me()?.id) {
      if ((await this.session.refresh()) !== 'authed') {
        await this.router.navigateByUrl('/login');
        return;
      }
      if (!this.me()?.instanceAdmin) {
        await this.router.navigateByUrl('/settings');
        return;
      }
    }
    await this.load();
  }
  async disconnect(): Promise<void> {
    const asked = this.disconnecting();
    if (!asked || this.busy()) return;
    const { user, from } = asked;
    this.busy.set(true);
    this.disconnectError.set('');
    try {
      await this.api.request(`users/${user.id}/oidc/${from.providerId}`, 'DELETE');
      this.disconnecting.set(null);
      this.editing.set({ ...user, connections: user.connections.filter((c) => c !== from) });
      this.toasts.ok(`${from.provider} was disconnected for ${user.username}.`);
      await this.load();
    } catch (e) {
      this.disconnectError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  askDelete(user: GardenUser): void {
    this.entry()?.markPristine();
    this.close();
    this.formError.set('');
    this.deleting.set(user);
  }
  async remove(): Promise<void> {
    const user = this.deleting();
    if (!user || this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    try {
      await this.api.request('users/' + user.id, 'DELETE');
      this.deleting.set(null);
      this.toasts.ok(`${user.username} was deleted.`);
      await this.load();
      afterNextRender(() => refocus(this.heading()?.nativeElement), { injector: this.injector });
    } catch (e) {
      this.formError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
}
