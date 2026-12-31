import type { GardenWatchQuery, WaterState } from '@canopy/contracts';
import type { UiIconName } from '../../ui/icon';

export type Watch = GardenWatchQuery['gardenWatch'];
export type Signal = Watch['signals'][number];
export type Outlook = Watch['watering'][number];
export type Sensor = Watch['sensors'][number];
export type PhotoCheck = Watch['photoChecks'][number];
export type WatchDay = Watch['days'][number];
export type Units = Watch['settings']['units'];

export const WATER: Record<
  WaterState,
  { label: string; tone: 'act' | 'watch' | 'calm'; order: number }
> = {
  WATER: { label: 'Water now', tone: 'act', order: 0 },
  CHECK: { label: 'Check the soil', tone: 'watch', order: 1 },
  WATERED: { label: 'Just watered', tone: 'calm', order: 4 },
  SOON: { label: 'Water soon', tone: 'watch', order: 2 },
  TOO_WET: { label: 'Let it dry', tone: 'watch', order: 3 },
  HOLD_FOR_RAIN: { label: 'Wait for rain', tone: 'calm', order: 5 },
  OK: { label: 'Fine for now', tone: 'calm', order: 6 },
  UNKNOWN: { label: 'Not enough data', tone: 'calm', order: 7 },
};
export const SEVERITY = {
  ACT: { label: 'Act today', tone: 'act' },
  WATCH: { label: 'Keep an eye on', tone: 'watch' },
  INFO: { label: 'Good to know', tone: 'calm' },
} as const;
export const VERDICT = {
  ACT: { label: 'Needs attention', tone: 'act' },
  WATCH: { label: 'Look again soon', tone: 'watch' },
  HEALTHY: { label: 'Looking good', tone: 'calm' },
  UNCLEAR: { label: 'Photo unclear', tone: 'calm' },
} as const;
export const SEASON = {
  WINTER: 'Winter',
  SPRING: 'Spring',
  SUMMER: 'Summer',
  AUTUMN: 'Autumn',
  TROPICAL: 'Tropical',
} as const;

export function signalIcon(kind: string): UiIconName {
  if (kind.startsWith('SOIL') || kind === 'DEMAND' || kind === 'DRY_SPELL') return 'drop';
  if (kind === 'PHOTO') return 'camera';
  if (kind === 'HEAT') return 'sun';
  if (kind === 'FROST') return 'snow';
  if (kind === 'WIND') return 'wind';
  if (kind === 'HEAVY_RAIN') return 'rain';
  return 'clock';
}
const SKY: Record<string, { icon: UiIconName; label: string; tone: string }> = {
  CLEAR: { icon: 'sun', label: 'Sunny', tone: 'sun' },
  PARTLY_CLOUDY: { icon: 'cloud-sun', label: 'Partly cloudy', tone: 'sun' },
  CLOUDY: { icon: 'cloud', label: 'Cloudy', tone: 'cloud' },
  RAIN: { icon: 'rain', label: 'Rain', tone: 'rain' },
  SNOW: { icon: 'snow', label: 'Snow', tone: 'cold' },
  STORM: { icon: 'storm', label: 'Storms', tone: 'rain' },
};
/** A picture and a word for one day. A sky nobody reported gets neither. */
export function skyOf(d: WatchDay): { icon: UiIconName; label: string; tone: string } {
  return SKY[d.sky ?? ''] ?? { icon: 'thermometer', label: '', tone: 'cloud' };
}
/** Cold enough at night for a gardener to notice: near this garden's frost line. */
export function coldNight(d: WatchDay, frostC: number): string {
  if (d.lowC == null || d.lowC > frostC + 2) return '';
  return d.lowC <= frostC ? 'Frost risk' : 'Cold night';
}
/** The next day with rain worth planning around, today included. */
export function nextRain(w: Watch): WatchDay | null {
  return w.days.find((d) => d.day >= w.today && (d.rainMm ?? 0) >= 1) ?? null;
}
export function dayName(day: string, today: string): string {
  return day === today
    ? 'Today'
    : new Date(`${day}T00:00:00`).toLocaleDateString('en-US', { weekday: 'long' });
}
export function temp(c: number | null | undefined, units: Units): string {
  if (c == null) return '–';
  return `${Math.round(units === 'IMPERIAL' ? (c * 9) / 5 + 32 : c)}°`;
}
export function rain(mm: number | null | undefined, units: Units): string {
  if (mm == null) return '–';
  if (mm < 0.2) return '0';
  return units === 'IMPERIAL'
    ? `${(mm / 25.4).toFixed(2)} in`
    : `${mm.toFixed(mm < 10 ? 1 : 0)} mm`;
}
export function byUrgency(rows: Outlook[]): Outlook[] {
  return [...rows].sort(
    (a, b) => WATER[a.state].order - WATER[b.state].order || a.plantName.localeCompare(b.plantName),
  );
}
export function needsWaterCare(o: Outlook): boolean {
  return o.state === 'WATER' || o.state === 'CHECK' || o.state === 'SOON';
}
export function throwProblems(problems: { message: string }[]): void {
  if (problems.length) throw new Error(problems.map((p) => p.message).join(' '));
}
export function message(e: unknown, fallback: string): string {
  return e instanceof Error && e.message ? e.message : fallback;
}

type Brief = NonNullable<Watch['brief']>;

/** What the garden is actually being judged by right now. */
export function checked(w: Watch): { weather: boolean; soil: boolean } {
  return {
    weather: w.weatherState === 'READY',
    soil: w.sensors.some((s) => s.state !== 'OFFLINE' && s.state !== 'WAITING'),
  };
}
/** Reassurance limited to what was checked. */
export function calmText(w: Watch): string {
  const { weather, soil } = checked(w);
  const forecast = {
    NOT_CONFIGURED: 'Weather is not checked, because your garden has no location yet.',
    WAITING: 'The first forecast has not arrived yet.',
    STALE: 'The forecast is out of date, so weather is not checked.',
    READY: '',
  }[w.weatherState];
  if (weather && soil) return 'Nothing unusual in the weather or soil.';
  if (weather)
    return w.sensors.length
      ? 'Nothing unusual in the weather. No soil sensor is reporting.'
      : 'Nothing unusual in the weather. Soil is not measured here.';
  if (soil) return `Nothing unusual in your soil readings. ${forecast}`;
  return w.weatherState === 'NOT_CONFIGURED'
    ? 'Nothing has been checked yet. Canopy needs your garden’s location or a soil sensor first.'
    : `Nothing has been checked yet. ${forecast}`;
}
/** Names of plants watered after the brief was asked for, that it speaks about. */
export function wateredAfter(w: Watch): string[] {
  const fresh = new Set(w.brief?.wateredSince ?? []);
  return w.watering.filter((o) => fresh.has(o.plantId)).map((o) => o.plantName);
}
/** A watering lookout whose plants have all been watered since. */
export function answered(w: Watch, l: Brief['lookouts'][number]): boolean {
  const plants = new Set<string>();
  for (const k of l.signalKeys) {
    const [kind, id] = k.split(':');
    if (kind === 'water' && id) plants.add(id);
    else if (kind === 'soil_dry' || kind === 'soil') {
      const s = w.sensors.find((x) => x.id === id);
      if (!s) return false;
      if (s.plantId) plants.add(s.plantId);
      else for (const o of w.watering) if (o.sensorId === s.id) plants.add(o.plantId);
    } else if (k !== 'weather' && k !== 'activity') return false; // about something else as well
  }
  return plants.size > 0 && [...plants].every((p) => w.brief?.wateredSince.includes(p));
}
export function names(list: string[]): string {
  if (list.length > 3) return `${list.slice(0, 2).join(', ')} and ${list.length - 2} more plants`;
  return list.length > 1 ? `${list.slice(0, -1).join(', ')} and ${list.at(-1)}` : (list[0] ?? '');
}

/** What still needs showing for one plant. The newest check speaks for it, but
 * a photo that shows too little, or is still being read, never hides an open
 * finding, and a problem stays beside a healthier photo until it is handled. */
export function openFindings(checks: PhotoCheck[], plantId: string): PhotoCheck[] {
  const out: PhotoCheck[] = [];
  let healthy = false;
  for (const [i, c] of checks.filter((x) => x.plantId === plantId).entries()) {
    const finding = c.state === 'READY' && (c.verdict === 'ACT' || c.verdict === 'WATCH');
    if (finding) {
      if (!c.dismissed && (c.verdict === 'ACT' || !healthy)) out.push(c);
      break; // older findings were overtaken by this one
    }
    if (i === 0 && !c.dismissed) out.push(c);
    healthy ||= c.state === 'READY' && c.verdict === 'HEALTHY';
  }
  return out;
}
