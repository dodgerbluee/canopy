import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import {
  IntegrationsDocument,
  RemoveIntegrationDocument,
  SaveEmailIntegrationDocument,
  SavePlantNetIntegrationDocument,
  TestEmailIntegrationDocument,
  TestPlantNetIntegrationDocument,
  type IntegrationKind,
  type IntegrationsFieldsFragment,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems } from '../garden/watch-data';

type Test = { succeeded: boolean; message: string };
const NAMES: Record<IntegrationKind, string> = { EMAIL: 'Email', PLANTNET: 'Pl@ntNet' };

/** Email and Pl@ntNet: one row each, with their fields in a modal. Values from
 * the server's environment are shown here too, until something is saved. */
@Component({
  selector: 'integration-settings',
  imports: [FormsModule, UiConfirm, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './integration-settings.html',
  styles: `
    .test {
      flex: 1 1 240px;
      display: flex;
      align-items: center;
      gap: var(--sp-3);
      min-width: 0;
      color: var(--text-muted);
      font-size: var(--fs-caption);
      line-height: var(--lh-caption);
      overflow-wrap: anywhere;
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
export class IntegrationSettings {
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly abort = new AbortController();
  private readonly entry = viewChild<UiEntryDialog>('entry');

  readonly names = NAMES;
  readonly data = signal<IntegrationsFieldsFragment | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly busy = signal(false);
  readonly testing = signal<IntegrationKind | null>(null);
  readonly tested = signal<Test | null>(null);
  readonly editing = signal<IntegrationKind | null>(null);
  readonly removing = signal<IntegrationKind | null>(null);
  readonly rows = computed(() => {
    const d = this.data();
    if (!d) return [];
    const { email, plantNet } = d;
    return [
      {
        kind: 'EMAIL' as const,
        status: email.status,
        detail: 'Sends the daily list of garden reminders.',
        where: email.status.source === 'NONE' ? '' : `${email.host} · to ${email.to}`,
      },
      {
        kind: 'PLANTNET' as const,
        status: plantNet.status,
        detail: 'Suggests a plant’s name from its photo. The photo is sent to Pl@ntNet.',
        where: '',
      },
    ];
  });

  draft = this.blank();

  constructor() {
    inject(DestroyRef).onDestroy(() => {
      this.abort.abort();
      this.draft = this.blank();
    });
    void this.load();
  }

  private blank() {
    return { on: true, secret: '', host: '', port: 587, username: '', from: '', to: '' };
  }
  status(kind: IntegrationKind) {
    const d = this.data()!;
    return kind === 'EMAIL' ? d.email.status : d.plantNet.status;
  }

  async load(): Promise<void> {
    this.error.set('');
    try {
      const d = resultData(await this.gql.query(IntegrationsDocument, {}, this.abort.signal));
      this.data.set(d.integrations);
    } catch {
      if (!this.abort.signal.aborted) this.error.set('Email and Pl@ntNet could not be loaded.');
    }
  }

  private fill(kind: IntegrationKind): void {
    const { status, ...email } = this.data()!.email;
    this.draft = { ...this.blank(), ...email };
    // Someone who sets one up wants it on.
    const now = kind === 'EMAIL' ? status : this.status(kind);
    this.draft.on = now.source === 'NONE' || now.on;
  }
  edit(kind: IntegrationKind): void {
    this.fill(kind);
    this.formError.set('');
    this.tested.set(null);
    this.editing.set(kind);
  }
  close(): void {
    this.editing.set(null);
    this.draft.secret = '';
  }

  private email() {
    const { on, secret, host, port, username, from, to } = this.draft;
    const expectedRevision = this.status('EMAIL').revision;
    return { on, host, port: Number(port), username, password: secret, from, to, expectedRevision };
  }
  private plantNet() {
    const { on, secret } = this.draft;
    return { on, apiKey: secret.trim(), expectedRevision: this.status('PLANTNET').revision };
  }

  private async run(work: () => Promise<void>): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    this.tested.set(null);
    try {
      await work();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.formError.set(message(e, 'That did not work. Try again.'));
    } finally {
      this.busy.set(false);
      this.testing.set(null);
    }
  }

  private async check(kind: IntegrationKind): Promise<Test> {
    this.testing.set(kind);
    const signal = this.abort.signal;
    const { result, problems } =
      kind === 'EMAIL'
        ? resultData(
            await this.gql.mutate(TestEmailIntegrationDocument, { input: this.email() }, signal),
          ).testEmailIntegration
        : resultData(
            await this.gql.mutate(
              TestPlantNetIntegrationDocument,
              { input: this.plantNet() },
              signal,
            ),
          ).testPlantNetIntegration;
    throwProblems(problems);
    return result ?? { succeeded: false, message: 'There was no answer.' };
  }
  /** With the values in use, from the row. */
  async test(kind: IntegrationKind): Promise<void> {
    this.fill(kind);
    await this.run(async () => {
      const { succeeded, message } = await this.check(kind);
      if (succeeded) this.toasts.ok(message);
      else this.toasts.error(message);
    });
    if (this.formError()) this.toasts.error(this.formError());
  }
  /** With what is in the form, saved or not. */
  testDraft(kind: IntegrationKind): Promise<void> {
    return this.run(async () => this.tested.set(await this.check(kind)));
  }

  save(kind: IntegrationKind): Promise<void> {
    return this.run(async () => {
      const signal = this.abort.signal;
      const { integrations, problems } =
        kind === 'EMAIL'
          ? resultData(
              await this.gql.mutate(SaveEmailIntegrationDocument, { input: this.email() }, signal),
            ).saveEmailIntegration
          : resultData(
              await this.gql.mutate(
                SavePlantNetIntegrationDocument,
                { input: this.plantNet() },
                signal,
              ),
            ).savePlantNetIntegration;
      throwProblems(problems);
      this.entry()?.markPristine();
      this.data.set(integrations!);
      this.close();
      this.toasts.ok(`${NAMES[kind]} saved`);
    });
  }

  remove(kind: IntegrationKind): Promise<void> {
    return this.run(async () => {
      const { integrations, problems } = resultData(
        await this.gql.mutate(
          RemoveIntegrationDocument,
          { kind, expectedRevision: this.status(kind).revision },
          this.abort.signal,
        ),
      ).removeIntegration;
      throwProblems(problems);
      this.data.set(integrations!);
      this.removing.set(null);
      this.toasts.ok(`${NAMES[kind]} settings removed`);
    });
  }
}
