import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
  ElementRef,
  afterRenderEffect,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { UiIcon } from '../../ui/icon';
import { AssistantNote } from '../assistant/assistant-note';
import { promptsFor } from '../assistant/garden-assistant';
import { GardenTimePipe } from './garden-time';
import { GardenWatchStore } from './garden-watch.store';
import { PhotoFinding } from './photo-finding';
import { SoilCard } from './soil-card';
import {
  SEASON,
  SEVERITY,
  WATER,
  answered,
  byUrgency,
  calmText,
  names,
  needsWaterCare,
  openFindings,
  rain,
  signalIcon,
  temp,
  wateredAfter,
  type Watch,
  type WatchDay,
  skyOf,
} from './watch-data';

@Component({
  selector: 'garden-watch-page',
  imports: [DatePipe, GardenTimePipe, RouterLink, UiIcon, PhotoFinding, SoilCard, AssistantNote],
  providers: [GardenWatchStore],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './watch.html',
  styleUrls: ['./watch.css', './watch-page.css'],
})
export class GardenWatchPage {
  protected readonly store = inject(GardenWatchStore);
  protected readonly severity = SEVERITY;
  protected readonly icon = signalIcon;
  protected readonly temp = temp;
  protected readonly sky = skyOf;
  protected readonly rain = rain;
  protected readonly answered = answered;
  protected readonly watered = (w: Watch) => names(wateredAfter(w));
  protected readonly prompts = promptsFor('garden');
  protected readonly jumps = [
    { id: 'brief', label: 'Brief' },
    { id: 'watering', label: 'Watering' },
    { id: 'soil', label: 'Soil' },
    { id: 'weather', label: 'Weather' },
    { id: 'photo-findings', label: 'Photos' },
  ];
  protected readonly waterLabels = WATER;
  protected readonly needs = needsWaterCare;
  protected readonly season = computed(() => {
    const s = this.store.watch()?.season;
    return s ? SEASON[s] : '';
  });
  protected readonly showAll = signal(false);
  protected readonly outlooks = computed(() => byUrgency(this.store.watch()?.watering ?? []));
  protected readonly shown = computed(() =>
    this.showAll() || this.outlooks().length <= 10 ? this.outlooks() : this.outlooks().slice(0, 8),
  );
  /** What is still open for each plant; the rest stays on its page. */
  protected readonly findings = computed(() => {
    const checks = this.store.watch()?.photoChecks ?? [];
    const plants = [...new Set(checks.map((c) => c.plantId))];
    return plants.flatMap((p) => openFindings(checks, p)).slice(0, 9);
  });
  /** Dry first, then wet, then anything not reporting. */
  private readonly sorted = computed(() => {
    const order = { DRY: 0, WET: 1, OFFLINE: 2, WAITING: 3, FROZEN: 4, GOOD: 5 };
    return [...(this.store.watch()?.sensors ?? [])].sort(
      (a, b) => order[a.state] - order[b.state] || a.name.localeCompare(b.name),
    );
  });
  protected readonly probes = this.sorted;
  /** The soil list below already shows dry and wet probes. */
  protected readonly warnings = computed(() =>
    (this.store.watch()?.signals ?? []).filter(
      (s) =>
        s.kind !== 'PHOTO' &&
        s.kind !== 'TREND' &&
        !((s.kind === 'SOIL_DRY' || s.kind === 'SOIL_WET') && s.sensorId),
    ),
  );
  /** Month-on-month change, worked out by Canopy with or without a model. */
  protected readonly trends = computed(() =>
    (this.store.watch()?.signals ?? []).filter((s) => s.kind === 'TREND'),
  );
  protected readonly verdict = computed(() => {
    const w = this.store.watch();
    if (!w) return '';
    const of = (state: string) => this.sorted().filter((s) => s.state === state);
    const parts: string[] = [];
    const urgent = this.warnings().find((s) => s.severity === 'ACT');
    if (urgent) parts.push(`${urgent.title}.`);
    for (const [state, word] of [
      ['DRY', 'dry'],
      ['WET', 'very wet'],
      ['OFFLINE', 'not reporting'],
    ]) {
      const list = of(state).map((s) => s.name);
      if (list.length)
        parts.push(
          list.length > 3
            ? `${list.length} probes are ${word}.`
            : `${names(list)} ${list.length === 1 ? 'is' : 'are'} ${word}.`,
        );
    }
    return parts.join(' ') || calmText(w);
  });
  private readonly wettest = computed(() =>
    Math.max(10, ...(this.store.watch()?.days ?? []).map((d) => d.rainMm ?? 0)),
  );
  private readonly strip = viewChild<ElementRef<HTMLElement>>('strip');
  private placed = false;
  constructor() {
    // Narrow screens open the two-week strip at today, once.
    afterRenderEffect(() => {
      const strip = this.strip()?.nativeElement;
      const today = strip?.querySelector<HTMLElement>('.is-today');
      if (!strip || !today || this.placed) return;
      this.placed = true;
      strip.scrollLeft = today.offsetLeft - 8;
    });
    void this.store.load();
  }
  protected bar(d: WatchDay): number {
    return d.rainMm == null || d.rainMm < 0.2 ? 1 : Math.max(4, (d.rainMm / this.wettest()) * 68);
  }
  protected evidence(keys: string[]): string[] {
    const w = this.store.watch();
    return keys.map((k) => {
      const s = w?.signals.find((x) => x.key === k);
      if (s) return `${s.title}. ${s.detail}`;
      const o = w?.watering.find((x) => `water:${x.plantId}` === k);
      if (o) return `${o.plantName}: ${o.reason}`;
      const p = w?.sensors.find((x) => `soil:${x.id}` === k);
      if (p) return `${p.name}: soil moisture readings`;
      const c = w?.photoChecks.find((x) => k.endsWith(x.id));
      if (c) return `Photo of ${c.plantName}: ${c.headline}`;
      if (k.startsWith('soil-weeks:')) {
        const probe = w?.sensors.find((x) => k === `soil-weeks:${x.id}`);
        return `${probe?.name ?? 'Soil sensor'}: average moisture, week by week`;
      }
      if (k.startsWith('habit:')) {
        const plant = w?.watering.find((x) => k === `habit:${x.plantId}`);
        return `${plant?.plantName ?? 'A plant'}: how often you water it in each season`;
      }
      if (k === 'weather') return 'Two weeks of weather for your area';
      if (k === 'activity') return 'Care you recorded';
      return k.startsWith('guide:')
        ? 'Regional growing guidance'
        : 'Earlier evidence that has since changed';
    });
  }
}
