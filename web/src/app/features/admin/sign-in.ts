import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { FormsModule } from '@angular/forms';
import {
  AccountsClient,
  type OIDCProvider,
  type OIDCProviders,
  type ProviderCheck,
} from '../../core/auth/accounts';
import { CallbackAddress } from './callback-address';
import { OwnPassword, ownPasswordProblem } from './own-password';
import { SessionService } from '../../core/auth/session';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { UiReveal } from '../../ui/reveal';

const people = (n: number) => (n === 1 ? '1 person is' : `${n} people are`);

/** What removing a provider means for the people who use it. */
export function removalText(p: OIDCProvider): string {
  const pause = 'To pause it, turn it off in Edit.';
  if (!p.connected) return `Nobody is connected to it. ${pause}`;
  const text = `${people(p.connected)} connected. ${
    p.connected === 1 ? 'Their connection is' : 'Their connections are'
  } deleted, and they sign in with their password or another provider. Their ${
    p.connected === 1 ? 'account stays' : 'accounts stay'
  }. ${pause}`;
  if (!p.stranded) return text;
  return `${text} ${p.stranded} of them ${
    p.stranded === 1 ? 'has' : 'have'
  } no other way to sign in. Set a password for them in Users first.`;
}

/** How people get in: passwords always, and any number of providers. */
@Component({
  selector: 'admin-sign-in',
  imports: [
    CallbackAddress,
    NgTemplateOutlet,
    OwnPassword,
    UiReveal,
    FormsModule,
    UiConfirm,
    UiEntryDialog,
    UiIcon,
    UiSetting,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './sign-in.html',
  styles: `
    .address {
      color: var(--text-primary);
      font-family: var(--font-mono);
      user-select: all;
    }
    .empty {
      padding-bottom: var(--sp-4);
      border-bottom: 1px solid var(--border-decorative);
    }
    /* Three steps: two side by side, the last one below them. */
    .steps {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(min(100%, 300px), 1fr));
      gap: var(--sp-4);
    }
    .step {
      display: grid;
      align-content: start;
      gap: var(--sp-4);
      min-width: 0;
      padding: var(--sp-4);
      border: 1px solid var(--border-decorative);
      border-radius: var(--radius-card);
    }
    .filled {
      border-color: transparent;
      background: var(--surface-raised);
    }
    .last {
      padding-block: 0;
      border-color: transparent;
    }
    .step-head {
      display: flex;
      gap: var(--sp-3);
    }
    .step-head h3 {
      margin: 0;
    }
    .step-head p {
      color: var(--text-muted);
      font-size: var(--fs-small);
      line-height: var(--lh-small);
    }
    .field .field-hint {
      margin: 0;
    }
    .number {
      flex: none;
      width: 24px;
      height: 24px;
      border-radius: 50%;
      background: var(--text-primary);
      color: var(--surface-base);
      font-size: var(--fs-caption);
      font-weight: 700;
      line-height: 24px;
      text-align: center;
    }
    .columns {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
      align-items: start;
      gap: var(--sp-4);
    }
    .switches {
      row-gap: 0;
    }
    .switches .switch-row {
      padding: var(--sp-2) 0;
      border-top: 0;
    }
    .test {
      flex: 1 1 240px;
      display: flex;
      align-items: center;
      gap: var(--sp-3);
      min-width: 0;
      color: var(--text-muted);
      font-size: var(--fs-caption);
      line-height: var(--lh-caption);
    }
    .test .btn {
      flex: none;
    }
    .bad {
      color: var(--danger);
    }
    @media (max-width: 767px) {
      .test {
        flex-basis: 100%;
      }
    }
  `,
})
export class AdminSignIn {
  private readonly api = inject(AccountsClient);
  private readonly toasts = inject(UiToasts);
  private readonly session = inject(SessionService);
  private readonly entry = viewChild<UiEntryDialog>('entry');
  readonly settings = signal<OIDCProviders | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  /** What testing the form found, shown beside the button. */
  readonly tested = signal<{ works: boolean | null; text: string } | null>(null);
  readonly busy = signal(false);
  /** The ID of the provider being tested from its row, or 'form'. */
  readonly testing = signal('');
  readonly open = signal(false);
  readonly deleting = signal<OIDCProvider | null>(null);
  /** The saved provider in the form; null while adding one. */
  readonly provider = signal<OIDCProvider | null>(null);
  protected readonly removalText = removalText;
  /** The providers whose people may join without an invite. */
  private readonly openProviders = computed(() =>
    (this.settings()?.providers ?? [])
      .filter((p) => p.enabled && p.autoJoin)
      .map((p) => p.displayName),
  );
  protected readonly openTo = computed(() =>
    new Intl.ListFormat('en', { type: 'disjunction' }).format(this.openProviders()),
  );
  protected readonly openBadge = computed(() => {
    const open = this.openProviders();
    return open.length > 1 ? `Open to ${open.length} providers` : `Open to ${open[0]}`;
  });
  protected readonly mine = computed(() => this.session.info()?.user);
  draft = this.blank();

  constructor() {
    void this.load();
  }
  private blank(c?: OIDCProvider | null) {
    return {
      displayName: c?.displayName ?? '',
      issuer: c?.issuer ?? '',
      clientId: c?.clientId ?? '',
      clientSecret: '',
      scopes: c?.scopes ?? 'openid,profile,email',
      enabled: c?.enabled ?? true,
      autoJoin: c?.autoJoin ?? false,
      revision: c?.revision ?? 0,
      currentPassword: '',
    };
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      this.settings.set(await this.api.request<OIDCProviders>('oidc/providers'));
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  edit(provider: OIDCProvider | null): void {
    this.provider.set(provider);
    this.draft = this.blank(provider);
    this.formError.set('');
    this.tested.set(null);
    this.open.set(true);
  }
  close(): void {
    this.open.set(false);
    this.draft.clientSecret = '';
    this.draft.currentPassword = '';
  }
  private async run(work: () => Promise<void>): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    this.tested.set(null);
    try {
      await work();
    } catch (e) {
      this.formError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  /** A new provider, or a different one behind the same button. */
  protected changesClient(): boolean {
    const d = this.draft;
    const p = this.provider();
    return (
      !p || d.issuer.trim() !== p.issuer || d.clientId.trim() !== p.clientId || !!d.clientSecret
    );
  }
  protected turnsOn(): boolean {
    return this.draft.enabled && !this.provider()?.enabled;
  }
  /** Letting a provider, or a different one, vouch for people takes your own
   * password. The server decides; this only asks for it in time. */
  private needsConfirming(): boolean {
    return this.changesClient() || this.turnsOn();
  }
  save(): Promise<void> {
    return this.run(async () => {
      if (!this.draft.displayName.trim()) throw new Error('Enter the name on the button.');
      const confirming = this.needsConfirming();
      const problem = confirming && ownPasswordProblem(this.mine(), this.draft.currentPassword);
      if (problem) throw new Error(problem);
      if (!confirming) this.draft.currentPassword = '';
      const saved = this.provider();
      await this.api.request(
        saved ? 'oidc/providers/' + saved.id : 'oidc/providers',
        saved ? 'PUT' : 'POST',
        this.draft,
      );
      this.entry()?.markPristine();
      this.close();
      this.toasts.ok('Provider saved');
      await this.load();
    });
  }
  /** Asks the server to try what is saved, or what is typed. */
  private async tryOut(
    provider: OIDCProvider | null,
    draft?: unknown,
  ): Promise<{ works: boolean | null; text: string }> {
    this.testing.set(draft ? 'form' : (provider?.id ?? ''));
    try {
      const { works, reason } = await this.api.request<ProviderCheck>(
        provider ? `oidc/providers/${provider.id}/test` : 'oidc/test',
        'POST',
        draft,
      );
      return { works, text: works ? 'It works' : reason };
    } catch (e) {
      return { works: false, text: (e as Error).message };
    } finally {
      this.testing.set('');
    }
  }
  test(p: OIDCProvider): Promise<void> {
    return this.run(async () => {
      const { works, text } = await this.tryOut(p);
      if (works) this.toasts.ok(`${p.displayName} works`);
      else if (works === null) this.toasts.ok(`${p.displayName}: ${text}`);
      else this.toasts.error(`${p.displayName}: ${text}`);
    });
  }
  testDraft(): Promise<void> {
    // The test needs no password, so it is not sent.
    const draft = { ...this.draft, currentPassword: '' };
    return this.run(async () => this.tested.set(await this.tryOut(this.provider(), draft)));
  }
  protected async copyCallback(address: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(address);
      this.toasts.ok('Callback address copied');
    } catch {
      // Plain HTTP has no clipboard access.
      this.toasts.error('Could not copy. Select the address and copy it yourself.');
    }
  }
  /** Counts who is connected at this moment before asking. */
  async askRemove(p: OIDCProvider): Promise<void> {
    await this.run(() => this.load());
    const now = this.settings()?.providers.find((q) => q.id === p.id);
    if (now && !this.error()) this.deleting.set(now);
  }
  remove(): Promise<void> {
    return this.run(async () => {
      const p = this.deleting();
      if (!p) return;
      await this.api.request('oidc/providers/' + p.id, 'DELETE');
      this.deleting.set(null);
      this.toasts.ok(`${p.displayName} was removed`);
      await this.load();
    });
  }
}
