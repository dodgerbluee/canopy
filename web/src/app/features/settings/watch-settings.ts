import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import {
  GardenWatchDocument,
  SaveWatchSettingsDocument,
  type SaveWatchSettingsInput,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems, type Units, type Watch } from '../garden/watch-data';

type Settings = Watch['settings'];
type Choice = 'AUTO' | 'ON' | 'OFF';
type Line = 'temp' | 'wind';
const fromChoice = (c: string): boolean | null => (c === 'AUTO' ? null : c === 'ON');

/** Choices save as soon as they are made. The three warning lines belong
 * together, so they are edited in one dialog. */
@Component({
  selector: 'watch-settings',
  imports: [FormsModule, RouterLink, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="watch-set-h">
      <div class="section-head">
        <div>
          <h2 id="watch-set-h">Garden watch</h2>
          <p class="caption">What your AI does by itself, and how Canopy tells you.</p>
        </div>
      </div>
      @if (settings(); as s) {
        <ui-setting
          title="Morning brief"
          [detail]="
            s.briefUnavailableReason ??
            describe(s.dailyBriefActive, s.briefModel, s.briefModelLocal)
          "
        >
          <select
            #brief
            class="input"
            aria-label="Morning brief"
            (change)="choose(brief, choice(s.dailyBrief), { dailyBrief: from(brief.value) })"
          >
            @for (c of choices; track c.value) {
              <option [value]="c.value" [selected]="c.value === choice(s.dailyBrief)">
                {{ c.label }}
              </option>
            }
          </select>
        </ui-setting>
        <ui-setting
          title="Check new photos"
          [detail]="
            s.photoUnavailableReason ??
            describe(s.photoChecksActive, s.photoModel, s.photoModelLocal)
          "
        >
          <select
            #photo
            class="input"
            aria-label="Check new photos"
            (change)="choose(photo, choice(s.photoChecks), { photoChecks: from(photo.value) })"
          >
            @for (c of choices; track c.value) {
              <option [value]="c.value" [selected]="c.value === choice(s.photoChecks)">
                {{ c.label }}
              </option>
            }
          </select>
        </ui-setting>
        <p class="caption after">
          Automatic means on when the model runs at home. A hosted model receives garden records and
          new photos, and may charge for them. It stops at your monthly AI limit.
          @if (s.briefUnavailableReason || s.photoUnavailableReason) {
            <a routerLink="/settings/integrations">Connect Qwen4 or another model</a>
          }
        </p>
        <ui-setting
          title="Urgent warnings in my inbox"
          detail="Frost, heat, dry soil and photo findings that need action."
        >
          <input
            #alerts
            type="checkbox"
            role="switch"
            aria-label="Put urgent warnings in my inbox"
            [checked]="s.alerts"
            (change)="toggleAlerts(alerts)"
          />
        </ui-setting>
        <ui-setting title="Weather units">
          <select
            #units
            class="input"
            aria-label="Weather units"
            (change)="choose(units, s.units, { units: asUnits(units.value) })"
          >
            <option value="IMPERIAL" [selected]="s.units === 'IMPERIAL'">°F and inches</option>
            <option value="METRIC" [selected]="s.units === 'METRIC'">°C and millimetres</option>
          </select>
        </ui-setting>
        <ui-setting title="Weather warnings" [detail]="lines(s)">
          <button type="button" class="btn" (click)="edit()">Edit warnings</button>
        </ui-setting>
      } @else if (!error()) {
        <p role="status" class="caption">Loading garden watch…</p>
      }
      @if (error()) {
        <p class="field-error" role="alert">
          {{ error() }}
          @if (!settings()) {
            <button type="button" class="btn" (click)="load()">Retry</button>
          }
        </p>
      }
    </section>

    <ui-entry-dialog
      #entry
      [open]="open()"
      title="Edit weather warnings"
      description="Canopy warns you when the forecast reaches one of these."
      size="compact"
      [busy]="busy()"
      (dismissed)="open.set(false)"
    >
      <form class="form" (ngSubmit)="saveWarnings()">
        <label for="w-frost"
          >Lows at or below, {{ degrees()
          }}<input
            id="w-frost"
            class="input"
            name="frost"
            type="number"
            step="any"
            required
            [(ngModel)]="frost"
            [disabled]="busy()"
        /></label>
        <p class="field-hint">
          Frost pools in low spots. If your garden runs colder than the forecast, raise this by a
          few degrees.
        </p>
        <label for="w-heat"
          >Highs at or above, {{ degrees()
          }}<input
            id="w-heat"
            class="input"
            name="heat"
            type="number"
            step="any"
            required
            [(ngModel)]="heat"
            [disabled]="busy()"
        /></label>
        <label for="w-wind"
          >Wind at or above, {{ speed()
          }}<input
            id="w-wind"
            class="input"
            name="wind"
            type="number"
            step="any"
            required
            [(ngModel)]="wind"
            [disabled]="busy()"
        /></label>
        @if (formError()) {
          <p class="field-error" role="alert">{{ formError() }}</p>
        }
        <div class="form-actions">
          <button type="button" class="btn" [disabled]="busy()" (click)="entry.requestClose()">
            Cancel
          </button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            {{ busy() ? 'Saving…' : 'Save warnings' }}
          </button>
        </div>
      </form>
    </ui-entry-dialog>`,
  styles: `
    .after {
      margin: 0;
      padding: var(--sp-3) 0;
      border-bottom: 1px solid var(--border-decorative);
    }
  `,
})
export class WatchSettings {
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly abort = new AbortController();
  private readonly entry = viewChild<UiEntryDialog>('entry');
  protected readonly choices: { value: Choice; label: string }[] = [
    { value: 'AUTO', label: 'Automatic' },
    { value: 'ON', label: 'On' },
    { value: 'OFF', label: 'Off' },
  ];
  readonly settings = signal<Settings | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly open = signal(false);
  readonly busy = signal(false);
  frost: number | null = null;
  heat: number | null = null;
  wind: number | null = null;
  /** Each save carries the revision the one before it produced. */
  private saving: Promise<unknown> = Promise.resolve();

  constructor() {
    inject(DestroyRef).onDestroy(() => this.abort.abort());
    void this.load();
  }
  protected readonly from = fromChoice;
  protected choice(v: boolean | null): Choice {
    return v === null ? 'AUTO' : v ? 'ON' : 'OFF';
  }
  protected asUnits(v: string): Units {
    return v as Units;
  }
  private units(): Units {
    return this.settings()?.units ?? 'METRIC';
  }
  protected degrees(): string {
    return this.units() === 'IMPERIAL' ? '°F' : '°C';
  }
  protected speed(): string {
    return this.units() === 'IMPERIAL' ? 'mph' : 'km/h';
  }
  protected lines(s: Settings): string {
    const temp = (c: number) => this.show(c, 'temp') + this.degrees();
    return `Lows at or below ${temp(s.frostC)}, highs at or above ${temp(s.heatC)}, wind at or above ${this.show(s.windKmh, 'wind')} ${this.speed()}.`;
  }
  protected describe(active: boolean, model: string | null, local: boolean): string {
    if (!active) return 'Currently off.';
    return `Currently on, using ${model ?? 'your model'}${local ? ' on your own hardware' : ', a hosted model'}.`;
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const d = resultData(await this.gql.query(GardenWatchDocument, {}, this.abort.signal));
      if (!this.abort.signal.aborted) this.settings.set(d.gardenWatch.settings);
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.error.set(message(e, 'Garden watch settings could not be loaded.'));
    }
  }
  private show(metric: number, kind: Line): number {
    if (this.units() === 'METRIC') return Math.round(metric * 10) / 10;
    return Math.round(kind === 'temp' ? (metric * 9) / 5 + 32 : metric * 0.621371);
  }
  /** A line nobody touched keeps its exact stored value, not the rounded one shown. */
  private read(shown: number, kind: Line, stored: number): number {
    if (shown === this.show(stored, kind)) return stored;
    const metric =
      this.units() === 'METRIC'
        ? shown
        : kind === 'temp'
          ? ((shown - 32) * 5) / 9
          : shown / 0.621371;
    return Math.round(metric * 10) / 10;
  }
  /** Saves one change on top of whatever is saved by then. */
  private save(change: Partial<SaveWatchSettingsInput>): Promise<void> {
    const work = this.saving.then(async () => {
      const s = this.settings()!;
      const r = resultData(
        await this.gql.mutate(
          SaveWatchSettingsDocument,
          {
            input: {
              dailyBrief: s.dailyBrief,
              photoChecks: s.photoChecks,
              units: s.units,
              alerts: s.alerts,
              frostC: s.frostC,
              heatC: s.heatC,
              windKmh: s.windKmh,
              ...change,
              expectedRevision: s.revision,
            },
          },
          this.abort.signal,
        ),
      ).saveWatchSettings;
      throwProblems(r.problems);
      if (!r.settings) throw new Error('Garden watch settings were not saved.');
      this.settings.set(r.settings);
      this.toasts.ok('Garden watch saved.');
    });
    this.saving = work.catch(() => undefined);
    return work;
  }
  private async instant(change: Partial<SaveWatchSettingsInput>, undo: () => void): Promise<void> {
    this.error.set('');
    try {
      await this.save(change);
    } catch (e) {
      if (this.abort.signal.aborted) return;
      undo();
      this.error.set(message(e, 'That was not saved.'));
    }
  }
  protected choose(
    field: HTMLSelectElement,
    was: string,
    change: Partial<SaveWatchSettingsInput>,
  ): Promise<void> {
    return this.instant(change, () => (field.value = was));
  }
  protected toggleAlerts(field: HTMLInputElement): Promise<void> {
    const alerts = field.checked;
    return this.instant({ alerts }, () => (field.checked = !alerts));
  }
  edit(): void {
    const s = this.settings();
    if (!s) return;
    this.frost = this.show(s.frostC, 'temp');
    this.heat = this.show(s.heatC, 'temp');
    this.wind = this.show(s.windKmh, 'wind');
    this.formError.set('');
    this.open.set(true);
  }
  async saveWarnings(): Promise<void> {
    const s = this.settings();
    if (!s || this.busy()) return;
    if (this.frost === null || this.heat === null || this.wind === null) {
      this.formError.set('Fill in the three warning lines.');
      return;
    }
    this.busy.set(true);
    this.formError.set('');
    try {
      await this.save({
        frostC: this.read(this.frost, 'temp', s.frostC),
        heatC: this.read(this.heat, 'temp', s.heatC),
        windKmh: this.read(this.wind, 'wind', s.windKmh),
      });
      this.entry()?.markPristine();
      this.open.set(false);
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.formError.set(message(e, 'The warnings were not saved.'));
    } finally {
      this.busy.set(false);
    }
  }
}
