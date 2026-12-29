import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { UiIcon } from '../../ui/icon';
import { GardenWatchStore } from './garden-watch.store';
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
  rain,
  signalIcon,
  temp,
  wateredAfter,
  type Signal,
  type Watch,
} from './watch-data';

/** Rows of the watering list on Today. */
const SHOWN = 4;

/** Whether evidence the brief cites is what this warning is about. */
function sameThing(key: string, s: Signal): boolean {
  if (key === s.key) return true;
  if (!s.kind.startsWith('SOIL')) return false;
  return key === `soil:${s.sensorId}` || s.plantIds.some((p) => key === `water:${p}`);
}

/** Today's lead: what deserves attention, what to water, what is coming. */
@Component({
  selector: 'garden-watch-panel',
  imports: [DatePipe, RouterLink, UiIcon],
  providers: [GardenWatchStore],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './watch-panel.html',
  styleUrl: './watch.css',
})
export class GardenWatchPanel {
  protected readonly store = inject(GardenWatchStore);
  protected readonly severity = SEVERITY;
  protected readonly waterLabels = WATER;
  protected readonly shown = SHOWN;
  protected readonly icon = signalIcon;
  protected readonly temp = temp;
  protected readonly rain = rain;
  protected readonly calmText = calmText;
  protected readonly watered = (w: Watch) => names(wateredAfter(w));
  protected readonly thirsty = computed(() =>
    byUrgency(this.store.watch()?.watering ?? []).filter(needsWaterCare),
  );
  protected readonly ahead = computed(() =>
    (this.store.watch()?.days ?? []).filter((d) => d.forecast).slice(0, 5),
  );
  readonly hasForecast = computed(() => this.ahead().length > 0);
  protected readonly season = computed(() => {
    const s = this.store.watch()?.season;
    return s ? SEASON[s] : '';
  });
  protected readonly todayBrief = computed(() => {
    const w = this.store.watch();
    return w?.brief && w.brief.day === w.today ? w.brief : null;
  });
  protected readonly headline = computed(() => {
    const w = this.store.watch();
    if (!w) return '';
    const brief = this.todayBrief();
    if (brief) return brief.headline;
    const urgent = w.signals.filter((s) => s.severity === 'ACT').length;
    if (urgent)
      return urgent === 1
        ? w.signals.find((s) => s.severity === 'ACT')!.title
        : `${urgent} things need you today`;
    const watching = w.signals.filter((s) => s.severity === 'WATCH').length;
    if (watching)
      return watching === 1
        ? 'One thing to keep an eye on'
        : `${watching} things to keep an eye on`;
    if (w.weatherState === 'NOT_CONFIGURED' && !w.sensors.length)
      return 'Give Canopy something to watch';
    const seen = checked(w);
    return seen.weather || seen.soil ? 'All quiet in the garden' : 'Nothing checked yet';
  });
  /** Everything measured and urgent, in measured words. The brief adds what to
   * do about it, then its other picks. */
  protected readonly items = computed(() => {
    const w = this.store.watch();
    if (!w) return [];
    const plantNames = new Map(w.watering.map((o) => [o.plantId, o.plantName]));
    const brief = this.todayBrief();
    // The rows of the watering list beside this one already say it.
    const listed = new Set(
      this.thirsty()
        .slice(0, SHOWN)
        .map((o) => o.plantId),
    );
    const signals = w.signals.filter(
      (s) =>
        !(s.kind.startsWith('SOIL') && s.plantIds.length && s.plantIds.every((p) => listed.has(p))),
    );
    const measured = (s: (typeof signals)[number]) => ({
      key: s.key,
      severity: s.severity,
      title: s.title,
      detail: s.detail,
      advice: [] as string[],
      icon: signalIcon(s.kind),
      plantId: s.plantIds.length === 1 ? s.plantIds[0] : null,
      plantName: plantNames.get(s.plantIds[0]) ?? 'plant',
    });
    const urgent = signals.filter((s) => s.severity === 'ACT');
    const rows = urgent.map(measured);
    if (brief?.lookouts.length) {
      const kinds = new Map(w.signals.map((s) => [s.key, s.kind]));
      const lookouts = brief.lookouts
        .filter((l) => {
          if (answered(w, l)) return false;
          const about = urgent.findIndex((s) => l.signalKeys.some((k) => sameThing(k, s)));
          if (about < 0) return true;
          if (l.action) rows[about].advice.push(l.action);
          return false;
        })
        .map((l) => ({
          key: l.title,
          severity: l.severity,
          title: l.title,
          detail: l.action || l.why,
          advice: [] as string[],
          icon: signalIcon(
            l.signalKeys
              .map((k) => kinds.get(k) ?? (/^(soil|water):/.test(k) ? 'SOIL' : ''))
              .find(Boolean) ?? '',
          ),
          plantId: l.plantIds.length === 1 ? l.plantIds[0] : null,
          plantName: plantNames.get(l.plantIds[0]) ?? 'plant',
        }));
      rows.push(...lookouts);
    } else rows.push(...signals.filter((s) => s.severity !== 'ACT').map(measured));
    return rows.slice(0, Math.max(3, urgent.length));
  });
  constructor() {
    void this.store.load();
  }
}
