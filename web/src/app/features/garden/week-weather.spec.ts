import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { describe, expect, it } from 'vitest';
import { watch } from './watch-fixture';
import { coldNight, skyOf, type Watch } from './watch-data';
import { WeekWeather } from './week-weather';

const day = (over: Partial<Watch['days'][number]>) => ({ ...watch().days[1], ...over });

describe('week of weather', () => {
  function text(w: Watch | null, rainStatus = ''): string {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const f = TestBed.createComponent(WeekWeather);
    f.componentRef.setInput('watch', w);
    f.componentRef.setInput('rainStatus', rainStatus);
    f.detectChanges();
    return f.nativeElement.textContent.replace(/\s+/g, ' ');
  }

  it('leads with the next rain and names each day’s sky', () => {
    const t = text(
      watch({
        days: [
          day({ rainMm: 0, sky: 'CLEAR', lowC: 3 }),
          day({ day: '2026-07-05', rainMm: 25.4, rainChance: 60, sky: 'RAIN' }),
        ],
      }),
    );
    expect(t).toContain('Next rain: Sunday');
    expect(t).toContain('About 1.00 in, 60% chance');
    expect(t).toContain('Sunny');
    expect(t).toContain('Cold night');
  });
  it('says when a dry week is expected, and never from an old or missing forecast', () => {
    expect(text(watch({ days: [day({ rainMm: 0 })] }))).toContain('No rain expected this week');
    TestBed.resetTestingModule();
    const stale = text(watch({ weatherState: 'STALE' }), 'STALE');
    expect(stale).toContain('out of date');
    expect(stale).toContain('Rain checks are behind');
    expect(stale).not.toContain('No rain');
    TestBed.resetTestingModule();
    expect(text(watch({ weatherState: 'NOT_CONFIGURED' }))).toContain('Set garden location');
  });
  it('gives no word for a sky nobody reported', () => {
    expect(skyOf(day({ sky: null })).label).toBe('');
    expect(coldNight(day({ lowC: 1 }), 2)).toBe('Frost risk');
    expect(coldNight(day({ lowC: null }), 2)).toBe('');
  });
});
