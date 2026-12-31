import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  afterNextRender,
  inject,
  signal,
  output,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import {
  AIConnectionsDocument,
  SaveAIConnectionDocument,
  SaveAIFeatureBindingsDocument,
  DeleteAIConnectionDocument,
  DiscoverAIModelsDocument,
  TestAIConnectionDocument,
  type AIConnectionSettingsFieldsFragment,
  type AIConnectionFieldsFragment,
  type AIConnectionFeature,
  type AIProviderProtocol,
  type SaveAIConnectionInput,
  type TestAIConnectionMutation,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { requestId } from '../../core/request-id';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { resultData } from '../calendar/calendar-data';
import { UiReveal } from '../../ui/reveal';
type Settings = AIConnectionSettingsFieldsFragment;
type Connection = AIConnectionFieldsFragment;
type TestResult = NonNullable<TestAIConnectionMutation['testAIConnection']['result']>;
const labels: Record<AIConnectionFeature, string> = {
  GARDEN: 'Garden brief, questions & research',
  VISION: 'Photo checks & comparison',
  RECEIPT: 'Receipt extraction',
};
const EXAMPLES: { name: string; endpoint: string; protocol: AIProviderProtocol; local: boolean }[] =
  [
    {
      name: 'Ollama',
      endpoint: 'http://host.docker.internal:11434/v1',
      protocol: 'OPENAI_COMPATIBLE',
      local: true,
    },
    {
      name: 'LM Studio',
      endpoint: 'http://host.docker.internal:1234/v1',
      protocol: 'OPENAI_COMPATIBLE',
      local: true,
    },
    {
      name: 'vLLM',
      endpoint: 'http://host.docker.internal:8000/v1',
      protocol: 'OPENAI_COMPATIBLE',
      local: true,
    },
    {
      name: 'OpenAI',
      endpoint: 'https://api.openai.com/v1',
      protocol: 'OPENAI_COMPATIBLE',
      local: false,
    },
    {
      name: 'Anthropic',
      endpoint: 'https://api.anthropic.com/v1',
      protocol: 'ANTHROPIC',
      local: false,
    },
    {
      name: 'Gemini',
      endpoint: 'https://generativelanguage.googleapis.com/v1beta',
      protocol: 'GEMINI',
      local: false,
    },
  ];
@Component({
  selector: 'ai-connection-status',
  imports: [UiReveal, FormsModule, UiConfirm, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './ai-status.html',
  styleUrl: './ai-status.css',
})
export class AiStatusPanel {
  private readonly gql = inject(GraphQLClient);
  private readonly abort = new AbortController();
  private readonly injector = inject(Injector);
  private readonly keys = new Map<string, string>();
  readonly editor = viewChild<UiEntryDialog>('editor');
  readonly assignmentDialog = viewChild<UiEntryDialog>('assignmentDialog');
  readonly data = signal<Settings | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly findError = signal('');
  private readonly findErrorBox = viewChild<ElementRef<HTMLElement>>('findErrorBox');
  /** Home servers first: they are what Canopy is built around. */
  readonly examples = EXAMPLES;
  readonly busy = signal(false);
  /** Which button to show as working while everything waits. */
  readonly doing = signal<'save' | 'test' | 'find' | null>(null);
  readonly open = signal(false);
  readonly assignmentsOpen = signal(false);
  readonly deleting = signal<Connection | null>(null);
  readonly result = signal<TestResult | null>(null);
  readonly notice = signal('');
  readonly models = signal<string[]>([]);
  readonly features: AIConnectionFeature[] = ['GARDEN', 'VISION', 'RECEIPT'];
  readonly labels = labels;
  readonly protocols: { value: AIProviderProtocol; label: string }[] = [
    {
      value: 'OPENAI_COMPATIBLE',
      label: 'OpenAI compatible · Qwen, Ollama, LM Studio, vLLM, OpenAI',
    },
    { value: 'ANTHROPIC', label: 'Anthropic · Claude' },
    { value: 'GEMINI', label: 'Google · Gemini' },
  ];
  draft: SaveAIConnectionInput = this.blank();
  apiKey = '';
  clearKey = false;
  hasKey = false;
  testVision = false;
  /** A new connection takes the features nothing else serves, unless declined. */
  useNow = true;
  /** Features may now run on something else. */
  readonly changed = output<void>();
  choices: Record<AIConnectionFeature, string> = {
    GARDEN: 'DEFAULT',
    VISION: 'DEFAULT',
    RECEIPT: 'DEFAULT',
  };
  private copyFrom: AIConnectionFeature | null = null;
  private copyEndpoint = '';
  private copyProtocol: AIProviderProtocol = 'OPENAI_COMPATIBLE';
  constructor() {
    inject(DestroyRef).onDestroy(() => {
      this.abort.abort();
      this.apiKey = '';
      this.keys.clear();
    });
    void this.load();
  }
  private blank(): SaveAIConnectionInput {
    return {
      id: '',
      name: '',
      protocol: 'OPENAI_COMPATIBLE',
      endpoint: '',
      model: '',
      deploymentLocal: false,
      supportsVision: false,
      externalConsent: false,
      reasoningEffort: '',
      tokenLimitField: 'MAX_TOKENS',
      expectedRevision: 0,
    };
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const d = resultData(await this.gql.query(AIConnectionsDocument, {}, this.abort.signal));
      if (!this.abort.signal.aborted) this.data.set(d.aiConnections);
    } catch {
      if (!this.abort.signal.aborted) this.error.set('AI connections could not be loaded.');
    }
  }
  edit(c?: Connection): void {
    this.reset();
    this.draft = c
      ? {
          id: c.id,
          name: c.name,
          protocol: c.protocol,
          endpoint: c.endpoint,
          model: c.model,
          deploymentLocal: c.deploymentLocal,
          supportsVision: c.supportsVision,
          externalConsent: c.externalConsent,
          reasoningEffort: c.reasoningEffort,
          tokenLimitField: c.tokenLimitField,
          expectedRevision: c.revision,
        }
      : this.blank();
    if (!c) this.draft.id = requestId();
    this.hasKey = c?.hasAPIKey ?? false;
    this.open.set(true);
  }
  copy(d: Settings['deploymentDefaults'][number]): void {
    this.edit();
    this.draft = {
      ...this.draft,
      name: d.model + ' · my connection',
      protocol: d.protocol,
      endpoint: d.endpoint,
      model: d.model,
      deploymentLocal: d.deploymentLocal,
      supportsVision: d.supportsVision,
      externalConsent: false,
      reasoningEffort: d.reasoningEffort,
      tokenLimitField: d.tokenLimitField,
    };
    this.copyFrom = d.feature;
    this.copyEndpoint = d.endpoint;
    this.copyProtocol = d.protocol;
    this.hasKey = d.hasAPIKey;
  }
  private reset(): void {
    this.apiKey = '';
    this.clearKey = false;
    this.hasKey = false;
    this.copyFrom = null;
    this.testVision = false;
    this.useNow = true;
    this.models.set([]);
    this.formError.set('');
    this.findError.set('');
    this.notice.set('');
    this.result.set(null);
    this.keys.clear();
  }
  close(): void {
    this.open.set(false);
    this.apiKey = '';
    this.copyFrom = null;
    this.keys.clear();
  }
  protocolChanged(value: AIProviderProtocol): void {
    this.draft.protocol = value;
    this.draft.reasoningEffort = '';
    this.models.set([]);
    this.result.set(null);
  }
  useExample(e: (typeof EXAMPLES)[number]): void {
    if (this.draft.protocol !== e.protocol) this.protocolChanged(e.protocol);
    this.draft.endpoint = e.endpoint;
    this.draft.deploymentLocal = e.local;
    this.models.set([]);
    this.findError.set('');
    this.result.set(null);
  }
  private input(): SaveAIConnectionInput {
    const input = {
      ...this.draft,
      endpoint: this.draft.endpoint.trim().replace(/\/+$/, ''),
      clearAPIKey: this.clearKey,
    };
    if (this.apiKey.trim()) input.apiKey = this.apiKey.trim();
    else delete input.apiKey;
    if (
      !this.apiKey.trim() &&
      !this.clearKey &&
      this.copyFrom &&
      input.endpoint === this.copyEndpoint &&
      input.protocol === this.copyProtocol
    )
      input.copyDeploymentKeyFrom = this.copyFrom;
    else delete input.copyDeploymentKeyFrom;
    return input;
  }
  /** Features with no model at all that the draft could serve. Receipts already
   * have local text recognition, so they are never moved silently. */
  idle(): AIConnectionFeature[] {
    const s = this.data();
    if (!s || this.draft.expectedRevision) return [];
    return this.features.filter(
      (f) =>
        f !== 'RECEIPT' &&
        (f !== 'VISION' || this.draft.supportsVision) &&
        (s.bindings.find((b) => b.feature === f)?.mode ?? 'DEFAULT') === 'DEFAULT' &&
        !s.deploymentDefaults.some((d) => d.feature === f),
    );
  }
  /** A hosted model is never put to work before the owner allows sending data. */
  mayUse(): boolean {
    return this.draft.deploymentLocal || !!this.draft.externalConsent;
  }
  idleNames(): string {
    return this.idle()
      .map((f) => labels[f])
      .join(' · ');
  }
  /** Returns what to tell the owner about the features. */
  private async assign(connectionId: string, features: AIConnectionFeature[]): Promise<string> {
    try {
      const input = features.map((feature) => ({
        feature,
        mode: 'CONNECTION' as const,
        connectionId,
        expectedRevision: this.data()?.bindings.find((b) => b.feature === feature)?.revision ?? 0,
      }));
      const p = resultData(
        await this.gql.mutate(
          SaveAIFeatureBindingsDocument,
          { input, clientMutationId: this.key('bindings', input) },
          this.abort.signal,
        ),
      ).saveAIFeatureBindings;
      this.problems(p.problems);
      return `Connection saved and in use for: ${features.map((f) => labels[f]).join(' · ')}.`;
    } catch {
      return 'Connection saved, but it could not be put to use. Open Choose connections to finish.';
    }
  }
  // Request identities are memory-only and keyed by the exact intended input.
  private key(operation: string, input: unknown): string {
    const signature = operation + JSON.stringify(input);
    let key = this.keys.get(signature);
    if (!key) {
      key = requestId();
      this.keys.set(signature, key);
    }
    return key;
  }
  private problems(problems: { message: string }[]): void {
    if (problems.length) throw Error(problems.map((p) => p.message).join(' '));
  }
  async save(): Promise<void> {
    if (this.busy()) return;
    this.doing.set('save');
    this.busy.set(true);
    this.formError.set('');
    try {
      const input = this.input();
      const p = resultData(
        await this.gql.mutate(
          SaveAIConnectionDocument,
          { input, clientMutationId: this.key('save', input) },
          this.abort.signal,
        ),
      ).saveAIConnection;
      this.problems(p.problems);
      if (!p.connection) throw Error('The connection was not saved.');
      if (this.abort.signal.aborted) return;
      const idle = this.useNow && this.mayUse() ? this.idle() : [];
      const notice = idle.length
        ? await this.assign(p.connection.id, idle)
        : input.expectedRevision
          ? 'Connection saved.'
          : 'Connection saved. Open Choose connections to start using it.';
      if (this.abort.signal.aborted) return;
      this.editor()?.markPristine();
      this.close();
      this.notice.set(notice);
      await this.load();
      this.changed.emit();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.formError.set(e instanceof Error ? e.message : 'Connection could not be saved.');
    } finally {
      this.doing.set(null);
      this.busy.set(false);
    }
  }
  async test(c?: Connection): Promise<void> {
    if (this.busy()) return;
    this.doing.set('test');
    this.busy.set(true);
    this.formError.set('');
    this.error.set('');
    this.result.set(null);
    try {
      const input = c
        ? { id: c.id, expectedRevision: c.revision, testVision: c.supportsVision }
        : { draft: this.input(), testVision: this.testVision && this.draft.supportsVision };
      const p = resultData(
        await this.gql.mutate(TestAIConnectionDocument, { input }, this.abort.signal),
      ).testAIConnection;
      this.problems(p.problems);
      if (!p.result) throw Error('No test result was returned.');
      if (this.abort.signal.aborted) return;
      this.result.set(p.result);
      if (c) await this.load();
    } catch (e) {
      if (!this.abort.signal.aborted)
        (c ? this.error : this.formError).set(
          e instanceof Error ? e.message : 'Connection test failed.',
        );
    } finally {
      this.doing.set(null);
      this.busy.set(false);
    }
  }
  async findModels(): Promise<void> {
    if (this.busy()) return;
    this.doing.set('find');
    this.busy.set(true);
    this.findError.set('');
    try {
      const p = resultData(
        await this.gql.mutate(DiscoverAIModelsDocument, { input: this.input() }, this.abort.signal),
      ).discoverAIModels;
      this.problems(p.problems);
      if (this.abort.signal.aborted) return;
      this.models.set(p.models);
      if (!this.draft.model && p.models.length) this.pickModel(p.models[0]);
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.findError.set(e instanceof Error ? e.message : 'Models could not be listed.');
    } finally {
      this.doing.set(null);
      this.busy.set(false);
    }
    if (this.findError())
      afterNextRender(
        () => {
          const box = this.findErrorBox()?.nativeElement;
          box?.focus({ preventScroll: true });
          box?.scrollIntoView?.({ block: 'nearest' });
        },
        { injector: this.injector },
      );
  }
  pickModel(model: string): void {
    this.draft.model = model;
    this.result.set(null);
    if (!this.draft.name) this.draft.name = model.slice(0, 120);
  }
  assignments(): void {
    this.formError.set('');
    this.keys.clear();
    for (const b of this.data()?.bindings ?? [])
      this.choices[b.feature] = b.mode === 'CONNECTION' ? (b.connectionId ?? 'DISABLED') : b.mode;
    this.assignmentsOpen.set(true);
  }
  async saveAssignments(): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    try {
      const input = this.features.map((feature) => {
        const value = this.choices[feature];
        return {
          feature,
          mode:
            value === 'DEFAULT'
              ? ('DEFAULT' as const)
              : value === 'DISABLED'
                ? ('DISABLED' as const)
                : ('CONNECTION' as const),
          connectionId: value === 'DEFAULT' || value === 'DISABLED' ? null : value,
          expectedRevision: this.data()?.bindings.find((b) => b.feature === feature)?.revision ?? 0,
        };
      });
      const p = resultData(
        await this.gql.mutate(
          SaveAIFeatureBindingsDocument,
          { input, clientMutationId: this.key('bindings', input) },
          this.abort.signal,
        ),
      ).saveAIFeatureBindings;
      this.problems(p.problems);
      if (!p.settings) throw Error('Feature choices were not saved.');
      if (this.abort.signal.aborted) return;
      this.data.set(p.settings);
      this.assignmentDialog()?.markPristine();
      this.assignmentsOpen.set(false);
      this.notice.set('AI feature choices saved. New requests use these connections.');
      this.changed.emit();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.formError.set(e instanceof Error ? e.message : 'Feature choices could not be saved.');
    } finally {
      this.busy.set(false);
    }
  }
  async remove(): Promise<void> {
    const c = this.deleting();
    if (!c || this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    try {
      const input = { id: c.id, expectedRevision: c.revision };
      const p = resultData(
        await this.gql.mutate(
          DeleteAIConnectionDocument,
          { input, clientMutationId: this.key('delete', input) },
          this.abort.signal,
        ),
      ).deleteAIConnection;
      this.problems(p.problems);
      if (!p.settings) throw Error('Connection was not removed.');
      if (this.abort.signal.aborted) return;
      this.data.set(p.settings);
      this.deleting.set(null);
      this.notice.set('Connection removed. Features assigned to it are turned off.');
      this.changed.emit();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.formError.set(e instanceof Error ? e.message : 'Connection could not be removed.');
    } finally {
      this.busy.set(false);
    }
  }
  bindingLabel(feature: AIConnectionFeature): string {
    const s = this.data(),
      b = s?.bindings.find((b) => b.feature === feature);
    if (b?.mode === 'DISABLED') return 'Off';
    if (b?.mode === 'CONNECTION')
      return s?.connections.find((c) => c.id === b.connectionId)?.name ?? 'Connection unavailable';
    const d = s?.deploymentDefaults.find((d) => d.feature === feature);
    return d
      ? 'Deployment default · ' + d.model
      : feature === 'RECEIPT'
        ? 'Deployment default · local OCR'
        : 'Deployment default · no chat model';
  }
}
