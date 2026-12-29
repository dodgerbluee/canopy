import { Pipe, type PipeTransform } from '@angular/core';

const STYLES = {
  moment: { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' },
  day: { month: 'short', day: 'numeric' },
  date: { month: 'short', day: 'numeric', year: 'numeric' },
} as const satisfies Record<string, Intl.DateTimeFormatOptions>;

/** A moment on the garden's own clock, as the advice beside it is worded.
 * Angular's date pipe takes only fixed offsets, not a named timezone. */
export function gardenTime(
  at: string,
  zone: string | null | undefined,
  style: keyof typeof STYLES = 'moment',
): string {
  const day = new Date(at);
  try {
    return day.toLocaleString('en-US', { ...STYLES[style], timeZone: zone || undefined });
  } catch {
    return day.toLocaleString('en-US', STYLES[style]); // a zone this browser does not know
  }
}

@Pipe({ name: 'gardenTime' })
export class GardenTimePipe implements PipeTransform {
  readonly transform = gardenTime;
}
