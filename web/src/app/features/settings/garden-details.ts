import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { SessionDocument, UpdateWorkspaceDocument, type SessionQuery } from '@canopy/contracts';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient } from '../../core/graphql/client';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems } from '../garden/watch-data';
import { GardenSettings } from '../seasons/garden-settings';

type Workspace = SessionQuery['session']['workspace'];

@Component({
  selector: 'garden-details',
  imports: [FormsModule, GardenSettings, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="garden-h">
      <div class="section-head"><h2 id="garden-h">Garden</h2></div>
      @if (error()) {
        <p class="field-error" role="alert">
          {{ error() }} <button type="button" class="btn" (click)="load()">Retry</button>
        </p>
      }
      @if (workspace(); as w) {
        <ui-setting title="Name" [detail]="w.displayName">
          @if (admin()) {
            <button type="button" class="btn" (click)="edit(w)">Edit garden</button>
          }
        </ui-setting>
        <ui-setting title="Currency" [detail]="w.defaultCurrency + ', for purchases and costs'" />
        <ui-setting title="Location and timezone" [detail]="place()">
          <garden-knowledge-settings (saved)="load()" />
        </ui-setting>
      } @else if (!error()) {
        <p class="caption" role="status">Loading your garden…</p>
      }
    </section>

    <ui-entry-dialog
      #entry
      [open]="open()"
      title="Edit garden"
      size="compact"
      [busy]="busy()"
      (dismissed)="open.set(false)"
    >
      <form class="form" (ngSubmit)="save()">
        <label for="garden-name"
          >Garden name<input
            id="garden-name"
            class="input"
            name="name"
            maxlength="160"
            required
            [(ngModel)]="draft.displayName"
            [disabled]="busy()"
        /></label>
        <label for="garden-currency"
          >Currency code<input
            id="garden-currency"
            class="input"
            name="currency"
            maxlength="3"
            required
            autocapitalize="characters"
            [(ngModel)]="draft.defaultCurrency"
            [disabled]="busy()"
        /></label>
        <p class="field-hint">
          Three letters, such as USD or EUR. Purchases you already saved keep the currency they were
          made in.
        </p>
        @if (formError()) {
          <p class="field-error" role="alert">{{ formError() }}</p>
        }
        <div class="form-actions">
          <button type="button" class="btn" [disabled]="busy()" (click)="entry.requestClose()">
            Cancel
          </button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            {{ busy() ? 'Saving…' : 'Save garden' }}
          </button>
        </div>
      </form>
    </ui-entry-dialog>`,
})
export class GardenDetails {
  private readonly gql = inject(GraphQLClient);
  private readonly session = inject(SessionService);
  private readonly toasts = inject(UiToasts);
  private readonly entry = viewChild<UiEntryDialog>('entry');
  readonly workspace = signal<Workspace | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly open = signal(false);
  readonly busy = signal(false);
  draft = { displayName: '', defaultCurrency: '' };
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
  edit(w: NonNullable<Workspace>): void {
    this.draft = { displayName: w.displayName, defaultCurrency: w.defaultCurrency };
    this.formError.set('');
    this.open.set(true);
  }
  async save(): Promise<void> {
    const w = this.workspace();
    const displayName = this.draft.displayName.trim();
    const defaultCurrency = this.draft.defaultCurrency.trim().toUpperCase();
    if (!w || this.busy()) return;
    if (!displayName || !/^[A-Z]{3}$/.test(defaultCurrency)) {
      this.formError.set('Enter a name and a three-letter currency code.');
      return;
    }
    this.busy.set(true);
    this.formError.set('');
    try {
      const r = resultData(
        await this.gql.mutate(UpdateWorkspaceDocument, {
          input: { displayName, defaultCurrency, expectedRevision: w.settingsRevision },
        }),
      ).updateWorkspace;
      throwProblems(r.problems);
      if (r.workspace) this.workspace.set(r.workspace);
      this.entry()?.markPristine();
      this.open.set(false);
      this.toasts.ok('Garden saved.');
    } catch (e) {
      this.formError.set(message(e, 'Your garden was not saved.'));
    } finally {
      this.busy.set(false);
    }
  }
}
