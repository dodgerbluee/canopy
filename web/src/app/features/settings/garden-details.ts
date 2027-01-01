import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { SessionDocument, UpdateWorkspaceDocument, type SessionQuery } from '@canopy/contracts';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient } from '../../core/graphql/client';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems } from '../garden/watch-data';
import { GardenSettings } from '../seasons/garden-settings';

type Workspace = SessionQuery['session']['workspace'];
type Field = 'displayName' | 'defaultCurrency';

@Component({
  selector: 'garden-details',
  imports: [GardenSettings, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="garden-h">
    <div class="section-head"><h2 id="garden-h">Garden</h2></div>
    @if (error()) {
      <p class="field-error" role="alert">
        {{ error() }} <button type="button" class="btn" (click)="load()">Retry</button>
      </p>
    }
    @if (workspace(); as w) {
      @if (admin()) {
        <ui-setting title="Name" detail="What everyone here sees">
          @if (problem().displayName; as p) {
            <p detail class="field-error" role="alert">{{ p }}</p>
          }
          <input
            #name
            class="input"
            maxlength="160"
            aria-label="Garden name"
            [attr.aria-invalid]="!!problem().displayName"
            [value]="w.displayName"
            (change)="save('displayName', name)"
            (keydown.escape)="restore('displayName', name)"
          />
        </ui-setting>
        <ui-setting
          title="Currency"
          detail="Three letters, such as USD or EUR. Purchases you already saved keep the currency they were made in."
        >
          @if (problem().defaultCurrency; as p) {
            <p detail class="field-error" role="alert">{{ p }}</p>
          }
          <input
            #currency
            class="input currency"
            maxlength="3"
            autocapitalize="characters"
            aria-label="Currency code"
            [attr.aria-invalid]="!!problem().defaultCurrency"
            [value]="w.defaultCurrency"
            (change)="save('defaultCurrency', currency)"
            (keydown.escape)="restore('defaultCurrency', currency)"
          />
        </ui-setting>
      } @else {
        <ui-setting title="Name" [detail]="w.displayName" />
        <ui-setting title="Currency" [detail]="w.defaultCurrency + ', for purchases and costs'" />
      }
      <ui-setting title="Location and timezone" [detail]="place()">
        <garden-knowledge-settings (saved)="load()" />
      </ui-setting>
    } @else if (!error()) {
      <p class="caption" role="status">Loading your garden…</p>
    }
  </section>`,
  styles: `
    input {
      flex: 0 1 260px;
      min-width: 0;
    }
    .currency {
      flex-basis: 84px;
      text-transform: uppercase;
    }
  `,
})
export class GardenDetails {
  private readonly gql = inject(GraphQLClient);
  private readonly session = inject(SessionService);
  private readonly toasts = inject(UiToasts);
  readonly workspace = signal<Workspace | null>(null);
  readonly error = signal('');
  readonly problem = signal<Partial<Record<Field, string>>>({});
  private saving: Promise<void> = Promise.resolve();
  protected readonly admin = computed(() => this.session.info()?.user?.role === 'ADMIN');
  protected readonly place = computed(() => {
    const w = this.workspace();
    if (!w?.location)
      return `Location not set · ${w?.timezone}. A location turns on the forecast, frost and heat warnings, and advice for your region.`;
    const { label, latitude, longitude } = w.location;
    return `${label || 'Your garden'} · ${latitude}, ${longitude} · ${w.timezone}`;
  });

  constructor() {
    void this.load();
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      this.workspace.set(resultData(await this.gql.query(SessionDocument)).session.workspace);
    } catch (e) {
      this.error.set(message(e, 'Your garden could not be loaded.'));
    }
  }
  restore(field: Field, input: HTMLInputElement): void {
    input.value = this.workspace()?.[field] ?? '';
    this.problem.update((p) => ({ ...p, [field]: '' }));
  }
  /** One change at a time, since each needs the revision the last one left. */
  save(field: Field, input: HTMLInputElement): Promise<void> {
    return (this.saving = this.saving.then(() => this.saveNow(field, input)));
  }
  private async saveNow(field: Field, input: HTMLInputElement): Promise<void> {
    const w = this.workspace();
    const typed = input.value.trim();
    const value = field === 'defaultCurrency' ? typed.toUpperCase() : typed;
    if (!w || value === w[field]) return;
    const wrong =
      field === 'displayName'
        ? !value && 'Enter a name.'
        : !/^[A-Z]{3}$/.test(value) && 'Enter a three-letter currency code.';
    this.problem.update((p) => ({ ...p, [field]: wrong || '' }));
    if (wrong) return;
    try {
      const r = resultData(
        await this.gql.mutate(UpdateWorkspaceDocument, {
          input: { [field]: value, expectedRevision: w.settingsRevision },
        }),
      ).updateWorkspace;
      throwProblems(r.problems);
      if (r.workspace) this.workspace.set(r.workspace);
      this.toasts.ok(field === 'displayName' ? 'Name saved.' : 'Currency saved.');
    } catch (e) {
      const text = message(e, 'This was not saved.');
      this.problem.update((p) => ({ ...p, [field]: text }));
    }
  }
}
