import { describe, expect, it } from 'vitest';
import type { Watch } from '../garden/watch-data';
import { outlook, photoCheck, watch } from '../garden/watch-fixture';
import { buildJobs, type JobInput } from './jobs';

const jobs = (w: Watch | null, over: Partial<JobInput> = {}) =>
  buildJobs({
    watch: w,
    due: [],
    ideas: [],
    plantName: () => 'Fig',
    today: '2026-07-01',
    watered: new Set(),
    seen: new Set(),
    ...over,
  });
const act = (key: string, title: string, over = {}) => ({
  ...watch().signals[0],
  key,
  title,
  detail: `${title}, measured.`,
  ...over,
});
const brief = (lookouts: { title: string; action: string; signalKeys: string[] }[], over = {}) => ({
  id: 'b1',
  day: '2026-07-01',
  headline: 'A calm day',
  summary: '',
  lookouts: lookouts.map((l) => ({ why: '', severity: 'INFO' as const, plantIds: [], ...l })),
  trends: [],
  model: 'qwen4',
  createdAt: '2026-07-01T11:00:00Z',
  wateredSince: [],
  ...over,
});

describe('jobs', () => {
  it('keeps every urgent measurement in its own words, with the brief’s advice under it', () => {
    const list = jobs(
      watch({
        photoChecks: [],
        watering: [],
        signals: [
          { ...act('rain', 'Rain later'), severity: 'WATCH' },
          act('heat', 'Extreme heat today'),
          act('frost', 'Hard frost tonight'),
          act('soil_dry:s9', 'Bed is dry at 12%', { kind: 'SOIL_DRY', sensorId: 's9' }),
        ],
        brief: brief([
          { title: 'Pleasantly warm', action: 'Shade the tomatoes.', signalKeys: ['heat'] },
          { title: 'Bed is a bit dry', action: 'Soak the bed.', signalKeys: ['soil:s9'] },
          { title: 'Check the ties', action: 'Look at them.', signalKeys: ['care'] },
        ]),
      }),
    );
    expect(list.map((j) => j.title)).toEqual([
      'Extreme heat today',
      'Hard frost tonight',
      'Bed is dry at 12%',
      'Rain later',
      'Check the ties',
    ]);
    expect(list[0].tips).toEqual(['Shade the tomatoes.']);
    expect(list[2].tips).toEqual(['Soak the bed.']);
  });

  it('never uses yesterday’s brief', () => {
    const old = brief([{ title: 'Old news', action: 'Do it.', signalKeys: [] }], {
      day: '2026-06-30',
    });
    expect(jobs(watch({ brief: old })).map((j) => j.title)).not.toContain('Old news');
  });

  it('says a dry plant once, as a watering job', () => {
    const dry = act('soil_dry:s1', 'Fig bed is dry', { kind: 'SOIL_DRY', plantIds: ['p1'] });
    const list = jobs(watch({ signals: [dry], photoChecks: [] }));
    expect(list.map((j) => j.title)).toEqual(['Water Fig']);
    expect(jobs(watch({ signals: [dry], photoChecks: [] }), { watered: new Set(['p1']) })).toEqual(
      [],
    );
  });

  it('folds a mild photo finding into a visit, and brings it back once that is answered', () => {
    const w = watch({
      signals: [],
      watering: [outlook({ state: 'CHECK' })],
      photoChecks: [photoCheck({ verdict: 'WATCH' })],
    });
    const [visit, ...rest] = jobs(w);
    expect(rest).toEqual([]);
    expect(visit.tips.join()).toContain('While you are there');
    expect(jobs(w, { seen: new Set([visit.key]) }).map((j) => j.kind)).toEqual(['photo']);
    expect(jobs(w, { watered: new Set(['p1']) }).map((j) => j.kind)).toEqual(['photo']);
  });

  it('gives an urgent photo finding its own job', () => {
    const w = watch({ signals: [], photoChecks: [photoCheck({ verdict: 'ACT' })] });
    expect(jobs(w).map((j) => j.kind)).toEqual(['water', 'photo']);
  });

  it('asks for a location, a model and probes only where they are missing', () => {
    const w = watch({
      weatherState: 'NOT_CONFIGURED',
      signals: [],
      watering: [],
      photoChecks: [],
      sensors: [],
    });
    expect(jobs(w).map((j) => j.key)).toEqual(['setup:location', 'setup:sensors']);
    w.settings.briefUnavailableReason = 'No text model is connected.';
    expect(jobs(w).map((j) => j.key)).toContain('setup:ai');
  });
});
