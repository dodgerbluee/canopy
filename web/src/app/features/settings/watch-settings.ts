import { ChangeDetectionStrategy, Component, DestroyRef, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { GardenWatchDocument, SaveWatchSettingsDocument } from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems, type Units, type Watch } from '../garden/watch-data';

type Choice = 'AUTO' | 'ON' | 'OFF';
const toChoice = (v: boolean | null): Choice => (v === null ? 'AUTO' : v ? 'ON' : 'OFF');
const fromChoice = (c: Choice): boolean | null => (c === 'AUTO' ? null : c === 'ON');

@Component({
  selector: 'watch-settings',
  imports: [FormsModule, RouterLink, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="watch-set-h">
    <div class="section-head">
      <div>
        <h2 id="watch-set-h">Garden watch</h2>
        <p class="caption">What your AI does by itself, and how Canopy tells you.</p>
      </div>
    </div>
    @if (settings(); as s) {
      <form (ngSubmit)="save()">
        <ui-setting
          title="Morning brief"
          [detail]="
            s.briefUnavailableReason ??
            describe(s.dailyBriefActive, s.briefModel, s.briefModelLocal)
          "
        >
          <select
            class="input"
            name="brief"
            aria-label="Morning brief"
            [(ngModel)]="brief"
            [disabled]="busy()"
          >
            <option value="AUTO">Automatic</option>
            <option value="ON">On</option>
            <option value="OFF">Off</option>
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
            class="input"
            name="photo"
            aria-label="Check new photos"
            [(ngModel)]="photo"
            [disabled]="busy()"
          >
            <option value="AUTO">Automatic</option>
            <option value="ON">On</option>
            <option value="OFF">Off</option>
          </select>
        </ui-setting>
        <p class="caption after">
          Automatic means on when the model runs at home. A hosted model receives garden records and
          new photos, and may charge for them. It stops at your monthly AI limit.
          @if (s.briefUnavailableReason || s.photoUnavailableReason) {
            <a routerLink="/settings/ai">Connect Qwen4 or another model</a>
          }
        </p>
        <ui-setting
          title="Urgent warnings in my inbox"
          detail="Frost, heat, dry soil and photo findings that need action."
        >
          <input
            type="checkbox"
            role="switch"
            name="alerts"
            aria-label="Put urgent warnings in my inbox"
            [(ngModel)]="alerts"
            [disabled]="busy()"
          />
        </ui-setting>
        <ui-setting title="Weather units">
          <select
            class="input"
            name="units"
            aria-label="Weather units"
            [ngModel]="units"
            (ngModelChange)="switchUnits($event)"
            [disabled]="busy()"
          >
            <option value="IMPERIAL">°F and inches</option>
            <option value="METRIC">°C and millimetres</option>
          </select>
        </ui-setting>
        <h3>Warn me about</h3>
        <ui-setting
          title="Cold"
          detail="Frost pools in low spots. If your garden runs colder than the forecast, raise this by a few degrees."
        >
          <span class="limit"
            ><label for="w-frost">Lows at or below, {{ degrees() }}</label
            ><input
              id="w-frost"
              class="input"
              name="frost"
              type="number"
              step="any"
              required
              [(ngModel)]="frost"
              [disabled]="busy()"
          /></span>
        </ui-setting>
        <ui-setting title="Heat">
          <span class="limit"
            ><label for="w-heat">Highs at or above, {{ degrees() }}</label
            ><input
              id="w-heat"
              class="input"
              name="heat"
              type="number"
              step="any"
              required
              [(ngModel)]="heat"
              [disabled]="busy()"
          /></span>
        </ui-setting>
        <ui-setting title="Wind">
          <span class="limit"
            ><label for="w-wind"
              >Wind at or above, {{ units === 'IMPERIAL' ? 'mph' : 'km/h' }}</label
            ><input
              id="w-wind"
              class="input"
              name="wind"
              type="number"
              step="any"
              required
              [(ngModel)]="wind"
              [disabled]="busy()"
          /></span>
        </ui-setting>
        <div class="actions save">
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            {{ busy() ? 'Saving…' : 'Save garden watch' }}
          </button>
        </div>
      </form>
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
  </section>`,
  styles: `
    h3 {
      padding: var(--sp-6) 0 var(--sp-2);
    }
    .after {
      margin: 0;
      padding: var(--sp-3) 0;
      border-bottom: 1px solid var(--border-decorative);
    }
    .limit {
      display: flex;
      align-items: center;
      gap: var(--sp-3);
      color: var(--text-muted);
      font-size: var(--fs-caption);
    }
    .limit .input {
      width: 88px;
    }
    .save {
      padding-top: var(--sp-4);
    }
  `,
})
export class WatchSettings {
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly abort = new AbortController();
  readonly settings = signal<Watch['settings'] | null>(null);
  readonly error = signal('');
  readonly busy = signal(false);
  brief: Choice = 'AUTO';
  photo: Choice = 'AUTO';
  units: Units = 'METRIC';
  alerts = true;
  frost: number | null = null;
  heat: number | null = null;
  wind: number | null = null;

  constructor() {
    inject(DestroyRef).onDestroy(() => this.abort.abort());
    void this.load();
  }
  protected degrees(): string {
    return this.units === 'IMPERIAL' ? '°F' : '°C';
  }
  protected describe(active: boolean, model: string | null, local: boolean): string {
    if (!active) return 'Currently off.';
    return `Currently on, using ${model ?? 'your model'}${local ? ' on your own hardware' : ', a hosted model'}.`;
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const d = resultData(await this.gql.query(GardenWatchDocument, {}, this.abort.signal));
      if (!this.abort.signal.aborted) this.apply(d.gardenWatch.settings);
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.error.set(message(e, 'Garden watch settings could not be loaded.'));
    }
  }
  /** Another card changed the models. Status follows; unsaved choices stay. */
  async refresh(): Promise<void> {
    if (!this.settings()) return this.load();
    try {
      const d = resultData(await this.gql.query(GardenWatchDocument, {}, this.abort.signal));
      if (!this.abort.signal.aborted && !this.busy()) this.settings.set(d.gardenWatch.settings);
    } catch {
      // The form keeps what it had; the next visit reads it again.
    }
  }
  private show(c: number, kind: 'temp' | 'wind', units = this.units): number {
    if (units === 'METRIC') return Math.round(c * 10) / 10;
    return Math.round(kind === 'temp' ? (c * 9) / 5 + 32 : c * 0.621371);
  }
  /** Whole °F or mph shown for a stored metric line keep that exact line when untouched. */
  private read(v: number | null, kind: 'temp' | 'wind', stored: number): number {
    const n = Number(v ?? NaN);
    if (n === this.show(stored, kind)) return stored;
    const metric =
      this.units === 'METRIC' ? n : kind === 'temp' ? ((n - 32) * 5) / 9 : n / 0.621371;
    return Math.round(metric * 10) / 10;
  }
  switchUnits(units: Units): void {
    const s = this.settings();
    if (!s) return;
    const lines = [
      this.read(this.frost, 'temp', s.frostC),
      this.read(this.heat, 'temp', s.heatC),
      this.read(this.wind, 'wind', s.windKmh),
    ];
    this.units = units;
    this.frost = this.show(lines[0], 'temp');
    this.heat = this.show(lines[1], 'temp');
    this.wind = this.show(lines[2], 'wind');
  }
  private apply(s: Watch['settings']): void {
    this.brief = toChoice(s.dailyBrief);
    this.photo = toChoice(s.photoChecks);
    this.units = s.units;
    this.alerts = s.alerts;
    this.frost = this.show(s.frostC, 'temp');
    this.heat = this.show(s.heatC, 'temp');
    this.wind = this.show(s.windKmh, 'wind');
    this.settings.set(s);
  }
  async save(): Promise<void> {
    const current = this.settings();
    if (!current || this.busy()) return;
    if (this.frost === null || this.heat === null || this.wind === null) {
      this.error.set('Fill in the three warning lines.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      const r = resultData(
        await this.gql.mutate(
          SaveWatchSettingsDocument,
          {
            input: {
              dailyBrief: fromChoice(this.brief),
              photoChecks: fromChoice(this.photo),
              units: this.units,
              alerts: this.alerts,
              frostC: this.read(this.frost, 'temp', current.frostC),
              heatC: this.read(this.heat, 'temp', current.heatC),
              windKmh: this.read(this.wind, 'wind', current.windKmh),
              expectedRevision: current.revision,
            },
          },
          this.abort.signal,
        ),
      ).saveWatchSettings;
      throwProblems(r.problems);
      if (!r.settings) throw new Error('Garden watch settings were not saved.');
      this.apply(r.settings);
      this.toasts.ok('Garden watch saved.');
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.error.set(message(e, 'Garden watch settings were not saved.'));
    } finally {
      this.busy.set(false);
    }
  }
}
