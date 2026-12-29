import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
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
import { GardenChatDialog } from '../assistant/garden-chat';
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
  checked,
  names,
  needsWaterCare,
  openFindings,
  rain,
  signalIcon,
  temp,
  wateredAfter,
  type Watch,
  type WatchDay,
} from './watch-data';

@Component({
  selector: 'garden-watch-page',
  imports: [DatePipe, GardenTimePipe, RouterLink, UiIcon, PhotoFinding, SoilCard, GardenChatDialog],
  providers: [GardenWatchStore],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './watch.html',
  styleUrls: ['./watch.css', './watch-page.css'],
})
export class GardenWatchPage {
  protected readonly store = inject(GardenWatchStore);
  protected readonly severity = SEVERITY;
  protected readonly waterLabels = WATER;
  protected readonly icon = signalIcon;
  protected readonly temp = temp;
  protected readonly rain = rain;
  protected readonly needs = needsWaterCare;
  protected readonly answered = answered;
  protected readonly calmText = calmText;
  protected readonly checked = checked;
  protected readonly watered = (w: Watch) => names(wateredAfter(w));
  protected readonly chatOpen = signal(false);
  protected readonly showAll = signal(false);
  protected readonly season = computed(() => {
    const s = this.store.watch()?.season;
    return s ? SEASON[s] : '';
  });
  protected readonly outlooks = computed(() => byUrgency(this.store.watch()?.watering ?? []));
  /** Plants whose outlook says something other than "carry on". */
  protected readonly attention = computed(() =>
    this.outlooks().filter((o) => o.state !== 'OK' && o.state !== 'UNKNOWN'),
  );
  protected readonly shown = computed(() => {
    if (this.showAll()) return this.outlooks();
    return this.attention().length ? this.attention().slice(0, 8) : this.outlooks().slice(0, 3);
  });
  /** Each thing is said once: photo findings have their own section, and a wet
   * or dry probe is already explained in its plants' watering outlook. */
  protected readonly measured = computed(() => {
    const listed = new Set(this.attention().map((o) => o.plantId));
    return (this.store.watch()?.signals ?? []).filter(
      (s) =>
        s.kind !== 'PHOTO' &&
        s.kind !== 'TREND' &&
        !(
          (s.kind === 'SOIL_DRY' || s.kind === 'SOIL_WET') &&
          s.plantIds.length > 0 &&
          s.plantIds.every((p) => listed.has(p))
        ),
    );
  });
  /** Month-on-month change, worked out by Canopy with or without a model. */
  protected readonly trends = computed(() =>
    (this.store.watch()?.signals ?? []).filter((s) => s.kind === 'TREND'),
  );
  protected readonly photoSignals = computed(
    () => (this.store.watch()?.signals ?? []).filter((s) => s.kind === 'PHOTO').length,
  );
  /** What is still open for each plant; the rest stays on its page. */
  protected readonly findings = computed(() => {
    const checks = this.store.watch()?.photoChecks ?? [];
    const plants = [...new Set(checks.map((c) => c.plantId))];
    return plants.flatMap((p) => openFindings(checks, p)).slice(0, 9);
  });
  private readonly wettest = computed(() =>
    Math.max(10, ...(this.store.watch()?.days ?? []).map((d) => d.rainMm ?? 0)),
  );
  /** Probes collapse to one row each where the page is a single column. */
  protected readonly narrow = signal(false);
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
    if (typeof window.matchMedia === 'function') {
      const query = window.matchMedia('(max-width: 760px)');
      const follow = () => this.narrow.set(query.matches);
      follow();
      query.addEventListener('change', follow);
      inject(DestroyRef).onDestroy(() => query.removeEventListener('change', follow));
    }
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
