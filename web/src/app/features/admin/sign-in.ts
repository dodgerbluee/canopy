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
import { OwnPassword, ownPasswordProblem } from './own-password';
import { SessionService } from '../../core/auth/session';
import { copyText } from '../../ui/copy';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { UiReveal } from '../../ui/reveal';

/** How people get in: passwords always, and one single sign-on provider. */
@Component({
  selector: 'admin-sign-in',
  imports: [
    OwnPassword,
    UiReveal,
    RouterLink,
    FormsModule,
    UiConfirm,
    UiEntryDialog,
    UiIcon,
    UiSetting,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './sign-in.html',
  styles: `
    .facts {
      padding: var(--sp-4) 0;
      border-bottom: 1px solid var(--border-decorative);
    }
    .copy-row {
      display: flex;
      flex-wrap: wrap;
      gap: var(--sp-2);
    }
    .copy-row .input {
      flex: 1 1 200px;
      min-width: 0;
    }
    .test {
      margin-right: auto;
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
  readonly draftResult = signal('');
  readonly busy = signal(false);
  readonly testing = signal(false);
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
      currentPassword: '',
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
    this.draftResult.set('');
    this.open.set(true);
  }
  close(): void {
    this.open.set(false);
    this.draft.clientSecret = '';
    this.draft.currentPassword = '';
  }
  private async run(work: () => Promise<void>, problem = this.formError): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    problem.set('');
    this.testResult.set('');
    this.draftResult.set('');
    try {
      await work();
    } catch (e) {
      problem.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  /** Letting a provider, or a different one, vouch for people takes your own
   * password. The server decides; this only asks for it in time. */
  protected needsConfirming(): boolean {
    const d = this.draft;
    const p = this.provider();
    return (
      !p ||
      d.issuer.trim() !== p.issuer ||
      d.clientId.trim() !== p.clientId ||
      !!d.clientSecret ||
      (d.enabled && !p.enabled)
    );
  }
  save(): Promise<void> {
    return this.run(async () => {
      const confirming = this.needsConfirming();
      const problem = confirming && ownPasswordProblem(this.mine(), this.draft.currentPassword);
      if (problem) throw new Error(problem);
      if (!confirming) this.draft.currentPassword = '';
      this.settings.set(await this.api.request<OIDCSettings>('oidc/settings', 'PUT', this.draft));
      this.entry()?.markPristine();
      this.close();
      this.toasts.ok('Provider saved. Test it before you rely on it.');
    });
  }
  /** Asks the server to look the provider up: what is saved, or what is typed. */
  private async tryOut(draft?: unknown): Promise<string> {
    this.testing.set(true);
    try {
      return (await this.api.request<{ message: string }>('oidc/test', 'POST', draft)).message;
    } finally {
      this.testing.set(false);
    }
  }
  test(): Promise<void> {
    return this.run(async () => this.testResult.set(await this.tryOut()), this.error);
  }
  testDraft(): Promise<void> {
    // The test needs no password, so it is not sent.
    const draft = { ...this.draft, currentPassword: '' };
    return this.run(async () => this.draftResult.set(await this.tryOut(draft)));
  }
  protected copy(field: HTMLInputElement): Promise<void> {
    return copyText(this.toasts, field.value, field);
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
