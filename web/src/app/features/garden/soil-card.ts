import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  signal,
} from '@angular/core';
import { SoilSeriesDocument } from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiIcon } from '../../ui/icon';
import { UiTrendChart, type TrendPoint } from '../../ui/trend-chart';
import { resultData } from '../calendar/calendar-data';
import { GardenTimePipe } from './garden-time';
import type { Sensor } from './watch-data';

const PERIODS = [7, 30, 90];
const DAY_MS = 24 * 3600_000;

@Component({
  selector: 'soil-card',
  imports: [GardenTimePipe, UiIcon, UiTrendChart],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./watch.css', './soil-card.css'],
  template: `@let s = sensor();
    <article class="card" [class.is-compact]="compact()">
      <div class="sensor-head">
        <div>
          <h3>
            @if (compact()) {
              <button
                type="button"
                class="sensor-toggle"
                [attr.aria-expanded]="open()"
                (click)="expanded.set(!expanded())"
              >
                {{ s.name }} <ui-icon name="chevrons" [size]="16" />
              </button>
            } @else {
              {{ s.name }}
            }
          </h3>
          <p class="caption">{{ s.plantName || s.locationName || 'Not placed yet' }}</p>
        </div>
        <div class="sensor-now">
          <strong class="num">{{
            s.moisturePct === null || s.state === 'OFFLINE' ? '–' : s.moisturePct!.toFixed(0) + '%'
          }}</strong>
          @if (!open()) {
            <span class="tone-label" [attr.data-tone]="tone()">{{ state() }}</span>
          }
        </div>
      </div>
      @if (open()) {
        <p>
          <span class="tone-label" style="margin: 0" [attr.data-tone]="tone()">{{ state() }}</span>
          {{ note() }}
        </p>
        @if (periods().length > 1) {
          <div class="seg" role="group" [attr.aria-label]="'Period for ' + s.name">
            @for (d of periods(); track d) {
              <button
                type="button"
                class="btn"
                [attr.aria-pressed]="days() === d"
                (click)="days.set(d)"
              >
                {{ d }} days
              </button>
            }
          </div>
        }
        @if (error()) {
          <p role="alert">
            {{ error() }} <button type="button" class="btn" (click)="load()">Retry</button>
          </p>
        } @else {
          <ui-trend-chart
            [points]="points()"
            [label]="'Soil moisture, ' + s.name"
            [low]="s.dryLine"
            [high]="s.wetLine"
          />
        }
        @if (s.observedAt) {
          <p class="caption">Last reading {{ s.observedAt | gardenTime: timezone() }}</p>
        }
      }
    </article>`,
})
export class SoilCard {
  private readonly gql = inject(GraphQLClient);
  private readonly abort = new AbortController();
  readonly sensor = input.required<Sensor>();
  readonly timezone = input<string | null>(null);
  /** One row until opened, for lists on narrow screens. */
  readonly compact = input(false);
  protected readonly expanded = signal(false);
  protected readonly open = computed(() => !this.compact() || this.expanded());
  protected readonly days = signal(7);
  protected readonly points = signal<TrendPoint[]>([]);
  protected readonly error = signal('');
  /** Days of readings held, once a loaded period turned out not to be full. */
  private readonly held = signal<number | null>(null);
  /** Periods that would show more than the one before them. */
  protected readonly periods = computed(() => {
    const held = this.held();
    return PERIODS.filter((_, i) => i === 0 || held === null || held > PERIODS[i - 1]);
  });
  private readonly key = computed(
    () => `${this.sensor().id}|${this.days()}|${this.sensor().observedAt}`,
  );
  protected readonly state = computed(
    () =>
      ({
        DRY: 'Dry.',
        GOOD: 'Comfortable.',
        WET: 'Very wet.',
        FROZEN: 'Probably frozen.',
        OFFLINE: 'Not reporting.',
        WAITING: 'Waiting for a reading.',
      })[this.sensor().state],
  );
  protected readonly tone = computed(
    () =>
      ({
        DRY: 'act',
        GOOD: 'calm',
        WET: 'watch',
        FROZEN: 'calm',
        OFFLINE: 'watch',
        WAITING: 'calm',
      })[this.sensor().state],
  );
  protected readonly note = computed(() => {
    const s = this.sensor();
    if (s.state === 'OFFLINE') return 'Check its battery and distance from the gateway.';
    if (s.state === 'FROZEN')
      return 'Frozen soil reads falsely dry. The reading counts again after a thaw.';
    const parts: string[] = [];
    if (s.changePerDay != null && Math.abs(s.changePerDay) >= 0.5)
      parts.push(
        `${s.changePerDay < 0 ? 'Losing' : 'Gaining'} ${Math.abs(s.changePerDay).toFixed(1)} points a day.`,
      );
    if (s.daysToDry != null && s.daysToDry < 14)
      parts.push(
        s.daysToDry < 1
          ? `Reaches its ${s.dryLine}% dry line within a day.`
          : `About ${Math.round(s.daysToDry)} days until its ${s.dryLine}% dry line.`,
      );
    if (s.lowBattery) parts.push('Battery is low.');
    return parts.join(' ');
  });
  constructor() {
    inject(DestroyRef).onDestroy(() => this.abort.abort());
    effect(() => {
      this.key();
      if (this.open()) void this.load();
    });
  }
  async load(): Promise<void> {
    const key = this.key();
    try {
      const d = resultData(
        await this.gql.query(
          SoilSeriesDocument,
          { sensorId: this.sensor().id, days: this.days() },
          this.abort.signal,
        ),
      );
      if (this.abort.signal.aborted || key !== this.key()) return;
      this.points.set(d.soilSeries.map((p) => ({ at: p.at, value: p.pct })));
      this.error.set('');
      await this.measure(d.soilSeries[0]?.at, key);
    } catch {
      if (!this.abort.signal.aborted && key === this.key())
        this.error.set('The trend could not be loaded.');
    }
  }
  /** A period that starts late may be a new probe or a gap. The longest
   * period tells them apart, so it is read once and only when needed. */
  private async measure(first: string | undefined, key: string): Promise<void> {
    const age = (at?: string) => (at ? (Date.now() - Date.parse(at)) / DAY_MS : 0);
    if (this.held() !== null || age(first) > this.days() - 1) return;
    const longest = PERIODS[PERIODS.length - 1];
    if (this.days() !== longest) {
      const d = await this.gql.query(
        SoilSeriesDocument,
        { sensorId: this.sensor().id, days: longest },
        this.abort.signal,
      );
      if (d.kind !== 'ok' || !d.data) return;
      first = d.data.soilSeries[0]?.at;
    }
    if (!this.abort.signal.aborted && key === this.key()) this.held.set(age(first));
  }
}
