import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import {
  GardenWatchDocument,
  LocationsDocument,
  PlantsDocument,
  SensorSourcesDocument,
} from '@canopy/contracts';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GraphQLClient } from '../../core/graphql/client';
import { ok, sensor, settle, watch } from '../garden/watch-fixture';
import { SensorSettings } from './sensor-settings';
import { WatchSettings } from './watch-settings';

const ha = {
  kind: 'HOME_ASSISTANT',
  baseUrl: 'http://ha.local:8123',
  hasCredential: true,
  hasToken: false,
  enabled: true,
  lastAttemptAt: null,
  lastSuccessAt: null,
  lastError: null,
  revision: 4,
};

describe('soil sensor settings', () => {
  let sources: unknown[];
  let mutate: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    sources = [];
    mutate = vi.fn();
    const query = vi.fn(async (doc: unknown) => {
      if (doc === SensorSourcesDocument) return ok({ sensorSources: sources });
      if (doc === GardenWatchDocument) return ok({ gardenWatch: watch() });
      if (doc === LocationsDocument)
        return ok({ locations: [{ id: 'l1', name: 'Bed', parent: null }] });
      if (doc === PlantsDocument)
        return ok({
          plants: {
            items: [{ id: 'p1', name: 'Fig' }],
            pageInfo: { hasNextPage: false, endCursor: null },
          },
        });
      throw new Error('unexpected query');
    });
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: GraphQLClient, useValue: { query, mutate } }],
    });
  });
  afterEach(() => TestBed.resetTestingModule());
  async function render() {
    const f = TestBed.createComponent(SensorSettings);
    f.detectChanges();
    await settle(f);
    return f;
  }

  it('connects, preselects new probes and forgets the token', async () => {
    const f = await render(),
      c = f.componentInstance;
    c.connect();
    c.haUrl = ' http://ha.local:8123 ';
    c.haToken = 'secret-token';
    mutate.mockResolvedValue(
      ok({
        saveHomeAssistant: {
          sensors: [
            { entityId: 'sensor.a', name: 'A', moisturePct: 40, added: false, likelySoil: true },
            {
              entityId: 'sensor.leak',
              name: 'Leak',
              moisturePct: 0,
              added: false,
              likelySoil: false,
            },
            { entityId: 'sensor.b', name: 'B', moisturePct: 50, added: true },
          ],
          problems: [],
        },
      }),
    );
    await c.saveHA();
    expect(mutate.mock.calls[0][1].input).toEqual({
      baseUrl: 'http://ha.local:8123',
      token: 'secret-token',
      enabled: true,
      expectedRevision: 0,
    });
    expect(c.haToken).toBe('');
    expect([...c.picked()]).toEqual(['sensor.a']);
    f.detectChanges();
    const boxes = () => (document.body.textContent ?? '').replace(/\s+/g, ' ');
    expect(boxes()).toContain('may not be soil');
  });

  it('keeps the saved token when the field is blank and shows a refusal in the dialog', async () => {
    sources = [ha];
    const f = await render(),
      c = f.componentInstance;
    c.connect();
    mutate.mockResolvedValue(
      ok({
        saveHomeAssistant: {
          sensors: [],
          problems: [{ message: 'Home Assistant refused the token.' }],
        },
      }),
    );
    await c.saveHA();
    expect(mutate.mock.calls[0][1].input).not.toHaveProperty('token');
    expect(mutate.mock.calls[0][1].input.expectedRevision).toBe(4);
    expect(c.formError()).toBe('Home Assistant refused the token.');
    expect(c.haOpen()).toBe(true);
  });

  it('offers a certificate fingerprint only for https and sends it', async () => {
    const f = await render(),
      c = f.componentInstance;
    c.connect();
    c.haUrl = 'http://ha:8123';
    c.haPin = 'AB:CD';
    mutate.mockResolvedValue(ok({ saveHomeAssistant: { sensors: [], problems: [] } }));
    await c.saveHA();
    expect(mutate.mock.calls[0][1].input).not.toHaveProperty('certificateFingerprint');
    c.connect();
    c.haUrl = 'https://ha:8123';
    c.haPin = 'AB:CD';
    await c.saveHA();
    expect(mutate.mock.calls[1][1].input.certificateFingerprint).toBe('AB:CD');
  });

  it('places a probe at one plant or one bed, never both', async () => {
    const f = await render(),
      c = f.componentInstance;
    await c.edit(sensor());
    expect(c.target).toBe('plant:p1');
    c.target = 'location:l1';
    mutate.mockResolvedValue(ok({ saveSoilSensor: { ok: true, problems: [] } }));
    await c.savePlace();
    expect(mutate.mock.calls[0][1].input).toMatchObject({
      id: 's1',
      plantId: null,
      locationId: 'l1',
      expectedRevision: 2,
    });
    expect(c.placing()).toBeNull();
  });

  it('explains a removed gateway channel and brings it back', async () => {
    sources = [
      {
        kind: 'ECOWITT',
        baseUrl: null,
        hasCredential: false,
        hasToken: true,
        certificateFingerprint: null,
        enabled: true,
        lastAttemptAt: null,
        lastSuccessAt: null,
        lastError: null,
        removedChannels: ['soilmoisture9'],
        revision: 1,
      },
    ];
    const f = await render(),
      c = f.componentInstance;
    c.removing.set({ ...watch().sensors[0], source: 'ECOWITT' });
    f.detectChanges();
    expect(document.body.textContent).toContain('Later uploads from this channel are skipped');
    c.removing.set(null);
    mutate.mockResolvedValue(ok({ restoreSoilChannel: { ok: true, problems: [] } }));
    await c.restore('soilmoisture9');
    expect(mutate.mock.calls[0][1]).toEqual({ channel: 'soilmoisture9' });
    expect(f.nativeElement.textContent).toContain('Channel 9');
  });

  it('shows a gateway address once, with the path it needs', async () => {
    const f = await render();
    mutate.mockResolvedValue(ok({ rotateSensorToken: { token: 'abc123', problems: [] } }));
    await f.componentInstance.createToken('ECOWITT');
    f.detectChanges();
    expect(f.nativeElement.textContent).toContain('/api/ingest/ecowitt/abc123');
  });
});

describe('garden watch settings', () => {
  afterEach(() => TestBed.resetTestingModule());
  it('keeps automatic as null and saves explicit choices', async () => {
    const mutate = vi.fn().mockResolvedValue(
      ok({
        saveWatchSettings: {
          settings: { ...watch().settings, dailyBrief: false, revision: 2 },
          problems: [],
        },
      }),
    );
    const query = vi.fn().mockResolvedValue(ok({ gardenWatch: watch() }));
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: GraphQLClient, useValue: { query, mutate } }],
    });
    const f = TestBed.createComponent(WatchSettings);
    f.detectChanges();
    await settle(f);
    const c = f.componentInstance;
    expect(c.brief).toBe('AUTO');
    c.brief = 'OFF';
    await c.save();
    expect(mutate.mock.calls[0][1].input).toEqual({
      dailyBrief: false,
      photoChecks: null,
      units: 'IMPERIAL',
      alerts: true,
      frostC: 2,
      heatC: 35,
      windKmh: 60,
      expectedRevision: 1,
    });
    expect(c.notice()).toBe('Saved.');
  });

  it('edits warning lines in the shown units without drifting', async () => {
    const mutate = vi
      .fn()
      .mockResolvedValue(ok({ saveWatchSettings: { settings: watch().settings, problems: [] } }));
    const query = vi.fn().mockResolvedValue(ok({ gardenWatch: watch() }));
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: GraphQLClient, useValue: { query, mutate } }],
    });
    const f = TestBed.createComponent(WatchSettings);
    f.detectChanges();
    await settle(f);
    const c = f.componentInstance;
    expect([c.frost, c.heat, c.wind]).toEqual([36, 95, 37]);
    c.frost = 41;
    c.switchUnits('METRIC');
    expect([c.frost, c.heat, c.wind]).toEqual([5, 35, 60]);
    await c.save();
    expect(mutate.mock.calls[0][1].input).toMatchObject({ frostC: 5, heatC: 35, windKmh: 60 });
    c.frost = null;
    await c.save();
    expect(mutate).toHaveBeenCalledTimes(1);
    expect(c.error()).toContain('warning lines');
  });
});
