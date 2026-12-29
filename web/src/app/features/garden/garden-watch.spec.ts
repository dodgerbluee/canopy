import { TestBed, type ComponentFixture } from '@angular/core/testing';
import type { Type } from '@angular/core';
import { provideRouter } from '@angular/router';
import {
  DismissPhotoCheckDocument,
  GardenWatchDocument,
  PhotoChecksDocument,
  RecordActivityDocument,
  RequestGardenBriefDocument,
  RequestPhotoCheckDocument,
  SoilSeriesDocument,
} from '@canopy/contracts';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GraphQLClient } from '../../core/graphql/client';
import { UiToasts } from '../../ui/toast';
import { SoilCard } from './soil-card';
import { PlantWatch } from './plant-watch';
import { GardenWatchPage } from './watch';
import { byUrgency, openFindings, rain, temp, type PhotoCheck, type Watch } from './watch-data';
import { FreshPhotos } from '../capture/fresh-photos';
import { gardenTime } from './garden-time';
import { GardenWatchStore } from './garden-watch.store';
import { ok, outlook, photoCheck, sensor, settle, watch } from './watch-fixture';
import { GardenWatchPanel } from './watch-panel';

describe('garden watch', () => {
  let current: Watch;
  let query: ReturnType<typeof vi.fn>;
  let mutate: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    current = watch();
    query = vi.fn(async (doc: unknown) =>
      doc === GardenWatchDocument
        ? ok({ gardenWatch: current })
        : ok({
            soilSeries: [
              { at: '2026-06-30T12:00:00Z', pct: 30 },
              { at: '2026-06-30T13:00:00Z', pct: 18 },
            ],
          }),
    );
    mutate = vi.fn();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: GraphQLClient, useValue: { query, mutate } }],
    });
  });
  afterEach(() => TestBed.resetTestingModule());
  async function render<T>(type: Type<T>, inputs: Record<string, unknown> = {}) {
    const f: ComponentFixture<T> = TestBed.createComponent(type);
    for (const [k, v] of Object.entries(inputs)) f.componentRef.setInput(k, v);
    f.detectChanges();
    await settle(f);
    return f;
  }
  const text = (f: ComponentFixture<unknown>) =>
    (f.nativeElement as HTMLElement).textContent!.replace(/\s+/g, ' ');
  const press = (f: ComponentFixture<unknown>, label: string) => {
    const b = [...(f.nativeElement as HTMLElement).querySelectorAll('button')].find((x) =>
      (x.getAttribute('aria-label') ?? x.textContent)!.includes(label),
    );
    expect(b, label).toBeTruthy();
    b!.click();
  };

  it('converts units and puts thirsty plants first', () => {
    expect(temp(40, 'IMPERIAL')).toBe('104°');
    expect(temp(null, 'METRIC')).toBe('–');
    expect(rain(25.4, 'IMPERIAL')).toBe('1.00 in');
    expect(rain(25.4, 'METRIC')).toBe('25 mm');
    expect(
      byUrgency([outlook({ state: 'OK' }), outlook({ state: 'CHECK' }), outlook()]).map(
        (o) => o.state,
      ),
    ).toEqual(['WATER', 'CHECK', 'OK']);
  });

  it('leads Today with the urgent signal, the forecast and only plants that need water', async () => {
    const f = await render(GardenWatchPanel);
    expect(text(f)).toContain('Extreme heat today');
    expect(text(f)).toContain('104°');
    expect(text(f)).toContain('Fig');
    expect(text(f)).not.toContain('Aloe');
    expect(f.componentInstance.hasForecast()).toBe(true);
  });

  it('uses today’s brief when there is one, and never yesterday’s', async () => {
    const brief = {
      id: 'b1',
      day: '2026-07-01',
      headline: 'Shade the tomatoes by noon',
      summary: 'Heat peaks at three.',
      lookouts: [
        {
          title: 'Heat',
          why: 'Hot.',
          action: 'Shade them.',
          severity: 'ACT' as const,
          signalKeys: ['heat'],
          plantIds: [],
        },
      ],
      trends: [],
      model: 'qwen4',
      createdAt: '2026-07-01T11:00:00Z',
      wateredSince: [],
    };
    current = watch({ brief });
    expect(text(await render(GardenWatchPanel))).toContain('Shade the tomatoes by noon');
    current = watch({ brief: { ...brief, day: '2026-06-30' } });
    expect(text(await render(GardenWatchPanel))).not.toContain('Shade the tomatoes');
  });

  it('never lets a brief hide an urgent measured warning', async () => {
    current = watch({
      brief: {
        id: 'b1',
        day: '2026-07-01',
        headline: 'A calm day',
        summary: '',
        lookouts: [
          {
            title: 'Check the ties',
            why: '',
            action: 'Look.',
            severity: 'INFO',
            signalKeys: ['wind'],
            plantIds: [],
          },
        ],
        trends: [],
        model: 'qwen4',
        createdAt: '2026-07-01T11:00:00Z',
        wateredSince: [],
      },
    });
    const f = await render(GardenWatchPanel);
    const rows = [...f.nativeElement.querySelectorAll('.lookouts strong')].map(
      (e) => e.textContent,
    );
    expect(rows).toEqual(['Extreme heat today', 'Check the ties']);
  });

  it('logs a watering in one tap without inventing an amount', async () => {
    mutate.mockResolvedValue(ok({ recordActivity: { activity: { id: 'a' }, problems: [] } }));
    const f = await render(GardenWatchPanel);
    press(f, 'Mark watered: Fig');
    await settle(f);
    const [doc, vars] = mutate.mock.calls[0];
    expect(doc).toBe(RecordActivityDocument);
    expect(vars.input).toEqual({ plantId: 'p1', kind: 'WATER', occurredAt: expect.any(String) });
    expect(text(f)).toContain('Logged');
  });

  it('does not claim a watering that the server refused', async () => {
    mutate.mockResolvedValue(ok({ recordActivity: { problems: [{ message: 'Not allowed.' }] } }));
    const f = await render(GardenWatchPanel);
    press(f, 'Mark watered: Fig');
    await settle(f);
    expect(text(f)).not.toContain('Logged');
    expect(TestBed.inject(UiToasts).toasts().at(-1)!.message).toBe('Not allowed.');
  });

  it('points an unconfigured garden at the two things worth connecting', async () => {
    current = watch({
      weatherState: 'NOT_CONFIGURED',
      days: [],
      signals: [],
      watering: [],
      sensors: [],
    });
    const f = await render(GardenWatchPanel);
    expect(text(f)).toContain('Set garden location');
    expect(text(f)).toContain('Connect soil sensors');
  });

  it('keeps Today usable when the watch cannot load', async () => {
    query.mockResolvedValue({ kind: 'network' });
    const f = await render(GardenWatchPanel);
    expect(text(f)).toContain('The rest of Today is unaffected');
  });

  it('shows brief, weather, soil trend and photo findings on the watch page', async () => {
    const f = await render(GardenWatchPage);
    expect(query.mock.calls.some((c) => c[0] === SoilSeriesDocument)).toBe(true);
    for (const t of [
      'Fig bed',
      '18%',
      'Losing 3.2 points a day',
      'Lower leaves are yellowing',
      'Possible reasons, not a diagnosis',
      'Two weeks of weather',
    ])
      expect(text(f)).toContain(t);
  });

  it('says a dry probe once, in its plant’s watering outlook', async () => {
    const dry = {
      key: 'soil_dry:s1',
      kind: 'SOIL_DRY',
      severity: 'ACT' as const,
      title: 'Fig bed is dry at 18%',
      detail: '',
      day: null,
      plantIds: ['p1'],
      sensorId: 's1',
    };
    current = watch({ signals: [dry] });
    expect(text(await render(GardenWatchPage))).not.toContain('Fig bed is dry at 18%');
    current = watch({ signals: [{ ...dry, plantIds: [] }] });
    expect(text(await render(GardenWatchPage))).toContain('Fig bed is dry at 18%');
  });

  it('lists plants that need something, and the rest on request', async () => {
    const f = await render(GardenWatchPage);
    const names = () =>
      [...f.nativeElement.querySelectorAll('.outlooks a')].map((e: Element) => e.textContent);
    expect(names()).toEqual(['Fig']);
    press(f, 'Show all 2 plants');
    await settle(f);
    expect(names()).toEqual(['Fig', 'Aloe']);
  });

  it('folds a probe to one row until it is opened, and reads its trend only then', async () => {
    const f = await render(SoilCard, { sensor: sensor(), compact: true });
    expect(text(f)).toContain('18%');
    expect(text(f)).toContain('Dry.');
    expect(text(f)).not.toContain('Losing');
    expect(query).not.toHaveBeenCalled();
    press(f, 'Fig bed');
    await settle(f);
    expect(text(f)).toContain('Losing 3.2 points a day');
    expect(query).toHaveBeenCalledTimes(1);
  });

  it('offers only the periods a probe has readings for', async () => {
    const day = 24 * 3600_000;
    const periods = async (heldDays: number) => {
      query.mockImplementation(async (_: unknown, v: { days: number }) =>
        ok({
          soilSeries: [Math.min(heldDays, v.days), 0].map((ago) => ({
            at: new Date(Date.now() - ago * day).toISOString(),
            pct: 40,
          })),
        }),
      );
      const f = await render(SoilCard, { sensor: sensor() });
      return {
        f,
        labels: () =>
          [...f.nativeElement.querySelectorAll('.seg button')].map((b: Element) =>
            b.textContent!.trim(),
          ),
      };
    };
    expect((await periods(3)).labels()).toEqual([]);
    const month = await periods(20);
    expect(month.labels()).toEqual(['7 days', '30 days', '90 days']);
    press(month.f, '30 days');
    await settle(month.f);
    expect(month.labels()).toEqual(['7 days', '30 days']);
  });

  it('asks for a brief, rechecks a photo and dismisses a finding', async () => {
    mutate.mockImplementation(async (doc: unknown) =>
      ok(
        doc === RequestGardenBriefDocument
          ? { requestGardenBrief: { ok: true, problems: [] } }
          : doc === RequestPhotoCheckDocument
            ? { requestPhotoCheck: { ok: true, problems: [] } }
            : { dismissPhotoCheck: { ok: true, problems: [] } },
      ),
    );
    const f = await render(GardenWatchPage);
    for (const label of ['Write today’s brief', 'Check again', 'Mark as handled']) {
      press(f, label);
      await settle(f);
    }
    expect(mutate.mock.calls.map((c) => c[0])).toEqual([
      RequestGardenBriefDocument,
      RequestPhotoCheckDocument,
      DismissPhotoCheckDocument,
    ]);
    expect(mutate.mock.calls[1][1]).toEqual({ photoId: 'ph1' });
  });

  it('says why AI is unavailable instead of offering a dead button', async () => {
    current = watch();
    current.settings.briefUnavailableReason = 'No text model is connected.';
    const f = await render(GardenWatchPage);
    expect(text(f)).toContain('No text model is connected.');
    expect(text(f)).toContain('Connect Qwen4 or another model');
    expect(text(f)).not.toContain('Write today’s brief');
  });

  it('shows a plant only its own evidence', async () => {
    current = watch({
      sensors: [sensor(), sensor({ id: 's2', name: 'Aloe pot', plantId: 'p2' })],
      photoChecks: [
        photoCheck({ id: 'c2', plantId: 'p2', headline: 'Aloe is fine' }),
        photoCheck(),
      ],
    });
    const f = await render(PlantWatch, { plantId: 'p1' });
    expect(text(f)).toContain('Water now');
    expect(text(f)).toContain('Fig bed');
    expect(text(f)).toContain('Lower leaves are yellowing');
    expect(text(f)).not.toContain('Aloe');
  });

  it('never reassures about something it has not checked', async () => {
    const calm = async (over: Partial<Watch>) => {
      current = watch({ signals: [], watering: [], ...over });
      const f = await render(GardenWatchPage);
      return (
        (f.nativeElement as HTMLElement).querySelector('[aria-labelledby="sig-h"]')?.textContent ??
        ''
      );
    };
    const blank = await calm({ sensors: [], days: [], weatherState: 'NOT_CONFIGURED' });
    expect(blank).toContain('Nothing has been checked yet');
    expect(blank).toContain('Set garden location');
    expect(blank).toContain('Connect soil sensors');
    expect(blank).not.toContain('Nothing unusual');
    expect(await calm({ sensors: [] })).toContain('Soil is not measured here');
    expect(await calm({ days: [], weatherState: 'NOT_CONFIGURED' })).toContain(
      'Weather is not checked',
    );
    expect(await calm({})).toContain('Nothing unusual in the weather or soil');
  });

  it('says a brief is older than a watering and retires its advice', async () => {
    const brief = {
      id: 'b1',
      day: '2026-07-01',
      headline: 'Water the fig',
      summary: 'It is dry.',
      lookouts: [
        {
          title: 'The fig is dry',
          why: 'Low probe.',
          action: 'Give it a slow soak.',
          severity: 'ACT' as const,
          signalKeys: ['water:p1'],
          plantIds: ['p1'],
        },
        {
          title: 'Heat and a dry fig',
          why: 'Both.',
          action: 'Shade it at noon.',
          severity: 'ACT' as const,
          signalKeys: ['water:p1', 'heat'],
          plantIds: ['p1'],
        },
      ],
      trends: [],
      model: 'qwen4',
      createdAt: '2026-07-01T11:00:00Z',
      wateredSince: ['p1'],
    };
    current = watch({ brief });
    const today = text(await render(GardenWatchPanel));
    expect(today).toContain('Written before you watered Fig');
    expect(today).not.toContain('Give it a slow soak');
    expect(today).toContain('Shade it at noon');
    const page = text(await render(GardenWatchPage));
    expect(page).toContain('you have watered since this was written');
    expect(page).not.toContain('Give it a slow soak');
  });

  it('calls a frozen probe frozen, never dry', async () => {
    const f = await render(SoilCard, {
      sensor: sensor({ state: 'FROZEN', moisturePct: 8, changePerDay: null, daysToDry: null }),
    });
    expect(text(f)).toContain('Probably frozen');
    expect(text(f)).not.toContain('Dry.');
    expect(f.nativeElement.querySelector('.tone-label').getAttribute('data-tone')).toBe('calm');
  });

  it('keeps monthly trends apart from today’s lookouts', async () => {
    current = watch({
      signals: [
        {
          key: 'trend:soil:s1',
          kind: 'TREND',
          severity: 'INFO',
          title: 'Fig bed is running drier than a month ago',
          detail: 'It averaged 34%, against 46%.',
          day: null,
          plantIds: ['p1'],
          sensorId: 's1',
        },
      ],
    });
    const f = await render(GardenWatchPage);
    const root = f.nativeElement as HTMLElement;
    const section = (id: string) =>
      root.querySelector(`[aria-labelledby="${id}"]`)?.textContent ?? '';
    expect(section('trend-h')).toContain('drier than a month ago');
    expect(section('sig-h')).not.toContain('drier than a month ago');
  });

  it('tells the story of earlier photo checks', async () => {
    query.mockImplementation(async (doc: unknown) =>
      doc === GardenWatchDocument
        ? ok({ gardenWatch: current })
        : doc === PhotoChecksDocument
          ? ok({
              photoChecks: [
                photoCheck(),
                photoCheck({ id: 'c0', headline: 'First spots', dismissed: true }),
                photoCheck({ id: 'cx', state: 'FAILED', verdict: null }),
              ],
            })
          : ok({ soilSeries: [] }),
    );
    const f = await render(PlantWatch, { plantId: 'p1' });
    expect(text(f)).toContain('Earlier photo checks (1)');
    expect(text(f)).toContain('First spots (handled)');
  });

  it('saves what a plant needs, with automatic as null', async () => {
    current = watch({ watering: [outlook({ waterNeed: 'HIGH', frostTender: true })] });
    const f = await render(PlantWatch, { plantId: 'p1' });
    expect(text(f)).toContain('Water need: high (automatic) · frost-tender');
    mutate.mockResolvedValue(ok({ savePlantWatch: { ok: true, problems: [] } }));
    const details = (f.nativeElement as HTMLElement).querySelector<HTMLDetailsElement>('.needs')!;
    details.open = true;
    details.dispatchEvent(new Event('toggle'));
    await settle(f);
    const frost = details.querySelector<HTMLSelectElement>('#need-frost')!;
    frost.value = 'no';
    frost.dispatchEvent(new Event('change'));
    press(f, 'Save needs');
    await settle(f);
    expect(mutate.mock.calls[0][1].input).toEqual({
      plantId: 'p1',
      waterNeed: null,
      frostTender: false,
      expectedRevision: 0,
    });
    expect(text(f)).toContain('Saved. The outlook above now uses it.');
  });

  const rows = (f: ComponentFixture<unknown>) =>
    [...(f.nativeElement as HTMLElement).querySelectorAll('.lookouts > li')].map((e) =>
      e.textContent!.replace(/\s+/g, ' ').trim(),
    );
  const briefWith = (lookouts: { title: string; action: string; signalKeys: string[] }[]) => ({
    id: 'b1',
    day: '2026-07-01',
    headline: 'A calm day',
    summary: '',
    lookouts: lookouts.map((l) => ({ why: '', severity: 'ACT' as const, plantIds: [], ...l })),
    trends: [],
    model: 'qwen4',
    createdAt: '2026-07-01T11:00:00Z',
    wateredSince: [],
  });
  const act = (key: string, title: string, over = {}) => ({
    ...watch().signals[0],
    key,
    title,
    detail: `${title}, measured.`,
    ...over,
  });

  it('keeps every urgent measurement first and in its own words, with the brief under it', async () => {
    current = watch({
      signals: [
        { ...act('rain', 'Rain later'), severity: 'WATCH' },
        act('heat', 'Extreme heat today'),
        act('frost', 'Hard frost tonight'),
        act('wind', 'Gale by noon'),
        act('soil_dry:s9', 'Bed is dry at 12%', { kind: 'SOIL_DRY', sensorId: 's9' }),
      ],
      brief: briefWith([
        { title: 'Pleasantly warm', action: 'Shade the tomatoes.', signalKeys: ['heat'] },
        { title: 'Bed is a bit dry', action: 'Soak the bed.', signalKeys: ['soil:s9'] },
        { title: 'Check the ties', action: 'Look at them.', signalKeys: ['care'] },
      ]),
    });
    const list = rows(await render(GardenWatchPanel));
    expect(list).toHaveLength(4);
    expect(list[0]).toContain('Extreme heat today, measured.Do: Shade the tomatoes.');
    expect(list[1]).toContain('Hard frost tonight');
    expect(list[2]).toContain('Gale by noon');
    expect(list[3]).toContain('Bed is dry at 12%, measured.Do: Soak the bed.');
    expect(list.join()).not.toContain('Pleasantly warm');
  });

  it('keeps a dry warning when its plant is not among the visible watering rows', async () => {
    const dry = act('soil_dry:s1', 'Fig bed is dry', { kind: 'SOIL_DRY', plantIds: ['p1'] });
    current = watch({ signals: [dry] });
    expect(rows(await render(GardenWatchPanel))).toEqual([]);
    current = watch({
      signals: [dry],
      watering: ['A', 'B', 'C', 'D', 'Fig'].map((n) =>
        outlook({ plantId: n === 'Fig' ? 'p1' : n, plantName: n }),
      ),
    });
    expect(rows(await render(GardenWatchPanel))[0]).toContain('Fig bed is dry');
  });

  it('keeps an open finding beside an unclear or healthier photo', () => {
    const c = (id: string, verdict: PhotoCheck['verdict'], over: Partial<PhotoCheck> = {}) =>
      photoCheck({ id, verdict, ...over });
    const open = (...checks: PhotoCheck[]) => openFindings(checks, 'p1').map((x) => x.id);
    expect(open(c('new', 'UNCLEAR'), c('old', 'WATCH'))).toEqual(['new', 'old']);
    expect(open(c('new', null, { state: 'PENDING' }), c('old', 'ACT'))).toEqual(['new', 'old']);
    expect(open(c('new', 'HEALTHY'), c('old', 'ACT'))).toEqual(['new', 'old']);
    expect(open(c('new', 'HEALTHY'), c('old', 'ACT', { dismissed: true }))).toEqual(['new']);
    expect(open(c('new', 'HEALTHY'), c('old', 'WATCH'))).toEqual(['new']);
    expect(open(c('new', 'UNCLEAR'), c('mid', 'HEALTHY'), c('old', 'ACT'))).toEqual(['new', 'old']);
    expect(open(c('new', 'WATCH'), c('old', 'ACT'))).toEqual(['new']);
    expect(open(c('new', 'UNCLEAR', { dismissed: true }), c('old', 'ACT'))).toEqual(['old']);
    expect(open(c('new', 'ACT', { plantId: 'p2' }), c('old', 'ACT'))).toEqual(['old']);
  });

  it('follows a new photo from “checking” to its finding, then stops asking', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    try {
      current = watch({ photoChecks: [] });
      const f = TestBed.createComponent(PlantWatch);
      f.componentRef.setInput('plantId', 'p1');
      const step = async (ms: number) => {
        await vi.advanceTimersByTimeAsync(ms);
        f.detectChanges();
        await vi.advanceTimersByTimeAsync(0);
        f.detectChanges();
      };
      const looks = () => query.mock.calls.filter((c) => c[0] === GardenWatchDocument).length;
      f.detectChanges();
      await step(0);
      expect(text(f)).not.toContain('Checking this photo');
      TestBed.inject(FreshPhotos).note('p1', 'ph9');
      f.detectChanges();
      await step(0);
      expect(text(f)).toContain('Checking this photo…');
      current = watch({
        photoChecks: [photoCheck({ id: 'c9', photoId: 'ph9', state: 'RUNNING', verdict: null })],
      });
      await step(4_000);
      expect(text(f).match(/Checking this photo…/g)).toHaveLength(1);
      current = watch({ photoChecks: [photoCheck({ id: 'c9', photoId: 'ph9' })] });
      await step(4_000);
      expect(text(f)).toContain('Lower leaves are yellowing');
      expect(text(f)).not.toContain('Checking this photo');
      const settled = looks();
      await step(60_000);
      expect(looks()).toBe(settled);
      f.destroy();
      await vi.advanceTimersByTimeAsync(600_000);
      expect(looks()).toBe(settled);
    } finally {
      vi.useRealTimers();
    }
  });

  it('backs off while a check hangs and gives up on one that never comes', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    try {
      current = watch({ photoChecks: [] });
      TestBed.inject(FreshPhotos).note('p1', 'old-photo');
      const store = TestBed.runInInjectionContext(() => new GardenWatchStore());
      const looks = () => query.mock.calls.length;
      await store.load();
      expect(store.awaiting()).toHaveLength(1);
      await vi.advanceTimersByTimeAsync(180_000);
      expect(store.awaiting()).toEqual([]);
      const after = looks();
      expect(after).toBeLessThan(14);
      await vi.advanceTimersByTimeAsync(200_000);
      expect(looks()).toBeLessThanOrEqual(after + 1);
      store.ngOnDestroy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('expects no check while photo checks are off', async () => {
    current = watch({ photoChecks: [] });
    current.settings.photoChecksActive = false;
    TestBed.inject(FreshPhotos).note('p1', 'ph9');
    expect(text(await render(PlantWatch, { plantId: 'p1' }))).not.toContain('Checking this photo');
  });

  it('tells times on the garden’s clock and charts the lines in use', async () => {
    expect(gardenTime('2026-07-01T02:30:00Z', 'America/Chicago')).toMatch(/^Jun 30, 9:30\sPM$/);
    expect(gardenTime('2026-07-01T02:30:00Z', 'Asia/Tokyo', 'day')).toBe('Jul 1');
    expect(gardenTime('2026-07-01T12:30:00Z', 'Not/AZone', 'date')).toContain('2026');
    const f = await render(SoilCard, {
      sensor: sensor({ dryLine: 22, daysToDry: 4, observedAt: '2026-07-01T02:30:00Z' }),
      timezone: 'Asia/Tokyo',
    });
    expect(text(f)).toContain('About 4 days until its 22% dry line.');
    expect(text(f)).toMatch(/Last reading Jul 1, 11:30\sAM/);
  });
});
