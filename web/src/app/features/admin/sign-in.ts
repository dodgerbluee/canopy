import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { RouterLink } from '@angular/router';
import { FormsModule } from '@angular/forms';
import { AccountsClient, type OIDCSettings } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { UiReveal } from '../../ui/reveal';

/** How people get in: passwords always, and one single sign-on provider. */
@Component({
  selector: 'admin-sign-in',
  imports: [UiReveal, RouterLink, FormsModule, UiConfirm, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './sign-in.html',
  styles: `
    .facts {
      padding: var(--sp-4) 0;
      border-bottom: 1px solid var(--border-decorative);
    }
    .form .facts {
      padding: 0 0 var(--sp-4);
    }
  `,
})
export class AdminSignIn {
  private readonly api = inject(AccountsClient);
  private readonly toasts = inject(UiToasts);
  private readonly session = inject(SessionService);
  private readonly entry = viewChild<UiEntryDialog>('entry');
  readonly settings = signal<OIDCSettings | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly testResult = signal('');
  readonly busy = signal(false);
  readonly open = signal(false);
  readonly deleting = signal(false);
  /** Revision 0 means nothing is saved yet. */
  protected readonly provider = computed(() =>
    this.settings()?.revision ? this.settings() : null,
  );
  /** The provider whose people may join without an invite, if any. */
  protected readonly openTo = computed(() => {
    const p = this.provider();
    return p?.enabled && p.autoJoin ? p.displayName : '';
  });
  protected readonly mine = computed(() => this.session.info()?.user);
  draft = this.blank();

  constructor() {
    void this.load();
  }
  private blank(c?: OIDCSettings | null) {
    return {
      displayName: c?.displayName || 'Single sign-on',
      issuer: c?.issuer ?? '',
      clientId: c?.clientId ?? '',
      clientSecret: '',
      enabled: c?.enabled ?? true,
      autoJoin: c?.autoJoin ?? false,
      revision: c?.revision ?? 0,
    };
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      this.settings.set(await this.api.request<OIDCSettings>('oidc/settings'));
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  edit(): void {
    this.draft = this.blank(this.provider());
    this.formError.set('');
    this.open.set(true);
  }
  close(): void {
    this.open.set(false);
    this.draft.clientSecret = '';
  }
  private async run(work: () => Promise<void>, problem = this.formError): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    problem.set('');
    this.testResult.set('');
    try {
      await work();
    } catch (e) {
      problem.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  save(): Promise<void> {
    return this.run(async () => {
      this.settings.set(await this.api.request<OIDCSettings>('oidc/settings', 'PUT', this.draft));
      this.entry()?.markPristine();
      this.close();
      this.toasts.ok('Provider saved. Test it before you rely on it.');
    });
  }
  test(): Promise<void> {
    return this.run(async () => {
      this.testResult.set(
        (await this.api.request<{ message: string }>('oidc/test', 'POST')).message,
      );
    }, this.error);
  }
  remove(): Promise<void> {
    return this.run(async () => {
      await this.api.request('oidc/settings', 'DELETE');
      this.deleting.set(false);
      this.toasts.ok('Provider removed.');
      await this.load();
    });
  }
}
