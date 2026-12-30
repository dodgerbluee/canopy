import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionService } from '../../core/auth/session';
import { UiToasts } from '../../ui/toast';
import { GardenAssistant } from '../assistant/garden-assistant';
import { watch } from '../garden/watch-fixture';
import type { Watch } from '../garden/watch-data';
import { TodayPage } from './today';
import { localToday, type AgendaItem } from '../care/care-view';

/** Due rows exactly as the frozen CareOccurrenceFields fragment ships. */
function occurrence(over: Partial<AgendaItem> = {}): Record<string, unknown> {
  return {
    id: 'oc-1',
    planId: 'p-1',
    plantId: 'pl-1',
    ruleKey: 'water',
    kind: 'ACTION',
    activityKind: 'WATER',
    occurrenceKey: 'water:1',
    originalDueDate: localToday(),
    currentDueDate: localToday(),
    snoozedUntil: null,
    status: 'DUE',
    completedActivityId: null,
    resolvedAt: null,
    planTimezone: 'UTC',
    reason: { text: 'Daily soak', evidence: [], missingFacts: [] },
    ...over,
  };
}

function overview(due: unknown[] = [], entries: unknown[] = [], conditions: unknown | null = null) {
  return {
    todayOverview: {
      dueTasks: {
        items: due,
        pageInfo: { endCursor: null, hasNextPage: false },
      },
      recentEntries: {
        items: entries,
        pageInfo: { endCursor: null, hasNextPage: false },
      },
      conditions,
      rainReview: {
        status: 'NOT_CONFIGURED',
        areaLabel: 'Your garden',
        checkedAt: null,
        proposals: [],
      },
    },
  };
}

const activityEntry = {
  __typename: 'ActivityEntry',
  id: 'je-1',
  plantId: 'pl-1',
  occurredAt: '2026-11-02T09:00:00Z',
  summary: 'Watered',
  activity: {
    id: 'a-1',
    plantId: 'pl-1',
    kind: 'WATER',
    occurredAt: '2026-11-02T09:00:00Z',
    timezone: 'UTC',
    note: null,
    quantity: '500',
    unit: 'ML',
    product: null,
    revision: 1,
    voidedAt: null,
  },
};

function stubFetch(handlers: Record<string, unknown>) {
  const calls: { op: string; vars: Record<string, unknown> }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_url: string, init: RequestInit) => {
      const body = JSON.parse(String(init.body)) as {
        query: string;
        variables?: object;
      };
      const op = /(?:query|mutation)\s+(\w+)/.exec(body.query)?.[1] ?? '';
      const vars = (body.variables ?? {}) as Record<string, unknown>;
      calls.push({ op, vars });
      let h = handlers[op];
      if (typeof h === 'function') h = await (h as (v: Record<string, unknown>) => unknown)(vars);
      if (h === 'network') throw new TypeError('fetch failed');
      if (h === '401') return new Response('', { status: 401 });
      return new Response(JSON.stringify({ data: h }), {
        status: 200,
        headers: { 'content-type': 'application/json' },
      });
    }),
  );
  return calls;
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('TodayPage', () => {
  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const session = TestBed.inject(SessionService);
    session.state.set('authed');
    session.info.set({
      workspaceId: 'w1',
      expiresAt: '2026-12-01T00:00:00Z',
      csrfToken: 'c',
    });
  });

  afterEach(() => vi.unstubAllGlobals());

  const plants = (items: unknown[] = [{ id: 'pl-1', name: 'Monstera' }]) => ({
    plants: { items, pageInfo: { endCursor: null, hasNextPage: false } },
  });

  function render(handlers: Record<string, unknown>) {
    stubFetch({ Plants: plants(), TodayOverview: overview(), ...handlers });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    return fixture;
  }

  const dialog = (): HTMLElement => {
    const panels = [...document.querySelectorAll<HTMLElement>('.dialog-panel')];
    expect(panels, 'exactly one care entry dialog is open').toHaveLength(1);
    return panels[0];
  };
  const textOf = (fixture: { nativeElement: HTMLElement }) =>
    fixture.nativeElement.textContent ?? '';
  const button = (root: HTMLElement, label: string) =>
    [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === label);
  const toastText = () =>
    TestBed.inject(UiToasts)
      .toasts()
      .map((t) => t.message)
      .join(' | ');

  const coverPlant = (id: string, name: string, category = 'FIG', hasCover = true) => ({
    id,
    name,
    category,
    type: 'INDIVIDUAL',
    cultivar: null,
    photoCount: hasCover ? 3 : 0,
    currentContext: null,
    coverPhoto: hasCover ? { asset: { id: 'photo-' + id } } : null,
  });

  it('reads the day, the garden watch and open suggestions', async () => {
    const calls = stubFetch({
      Plants: plants(),
      TodayOverview: overview([occurrence()]),
    });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    // T34 added the supplementary read behind the suggestions slot
    expect(calls.map((c) => c.op).sort()).toEqual([
      'GardenWatch',
      'Plants',
      'Session',
      'SuggestionsPage',
      'TodayOverview',
    ]);
    expect(textOf(fixture)).toContain('Monstera');
    expect(textOf(fixture)).toContain('Daily soak');
  });

  it('empty garden offers the opt-in starter, never seeds silently', async () => {
    stubFetch({ Plants: plants([]), TodayOverview: overview() });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Add your first plant');
    expect(button(fixture.nativeElement, 'Try the starter collection')).toBeTruthy();
  });

  it('completes watering in one tap, and never invents an amount', async () => {
    const calls = stubFetch({ Plants: plants(), TodayOverview: overview([occurrence()]) });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Complete')!.click();
    await flush();
    const sent = calls.find((c) => c.op === 'CompleteOccurrence')!.vars['input'];
    expect(sent).toEqual({ occurrenceId: 'oc-1', expectedRevision: 1 });
  });

  it('refuses an amount that is not a number', async () => {
    const calls = stubFetch({ Plants: plants(), TodayOverview: overview([occurrence()]) });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Log an amount')!.click();
    fixture.detectChanges();
    (dialog().querySelector('input[name="quantity"]') as HTMLInputElement).value = 'a lot';
    button(dialog(), 'Confirm')!.click();
    await flush();
    expect(toastText()).toContain('Enter the quantity as a number');
    expect(calls.some((c) => c.op === 'CompleteOccurrence')).toBe(false);
  });

  it('offers tomorrow as the snooze date', async () => {
    const fixture = render({ TodayOverview: overview([occurrence()]) });
    await flush();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Snooze')!.click();
    fixture.detectChanges();
    const until = dialog().querySelector('input[name="until"]') as HTMLInputElement;
    expect(until.value > localToday()).toBe(true);
  });

  it('complete sends the frozen input shape and re-reads the whole composition', async () => {
    const calls = stubFetch({
      Plants: plants([coverPlant('pl-1', 'Meyer Lemon', 'CITRUS'), coverPlant('fig', 'Alma Fig')]),
      TodayOverview: vi
        .fn()
        .mockResolvedValueOnce(overview([occurrence()]))
        .mockResolvedValue(overview([], [activityEntry])),
      CompleteOccurrence: {
        completeOccurrence: {
          occurrence: { id: 'oc-1', status: 'COMPLETED' },
          activity: { id: 'a-1', kind: 'WATER' },
          problems: [],
        },
      },
    });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();

    button(fixture.nativeElement, 'Log an amount')!.click();
    fixture.detectChanges();
    const qty = dialog().querySelector('input[name="quantity"]') as HTMLInputElement;
    const unit = dialog().querySelector('select[name="unit"]') as HTMLSelectElement;
    qty.value = '2.5';
    unit.value = 'L';
    button(dialog(), 'Confirm')!.click();
    await flush();
    fixture.detectChanges();

    const mut = calls.find((c) => c.op === 'CompleteOccurrence');
    expect(mut?.vars).toMatchObject({
      input: {
        occurrenceId: 'oc-1',
        expectedRevision: 1,
        quantity: '2.5',
        unit: 'L',
      },
    });
    // the composition is re-read, not locally patched: the job is gone
    expect(textOf(fixture)).not.toContain('Water: Meyer Lemon');
    expect(calls.filter((c) => c.op === 'TodayOverview').length).toBe(2);
  });

  it('conflict syncs the revision and says nothing was saved', async () => {
    let attempts = 0;
    const calls = stubFetch({
      Plants: plants(),
      TodayOverview: overview([occurrence()]),
      CompleteOccurrence: () => {
        attempts++;
        return attempts === 1
          ? {
              completeOccurrence: {
                occurrence: null,
                activity: null,
                problems: [
                  {
                    code: 'CONFLICT',
                    field: null,
                    message: 'Changed elsewhere',
                    currentRevision: 3,
                  },
                ],
              },
            }
          : {
              completeOccurrence: {
                occurrence: { id: 'oc-1', status: 'COMPLETED' },
                activity: { id: 'a-1', kind: 'WATER' },
                problems: [],
              },
            };
      },
    });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();

    button(fixture.nativeElement, 'Log an amount')!.click();
    fixture.detectChanges();
    const qty = dialog().querySelector('input[name="quantity"]') as HTMLInputElement;
    const unit = dialog().querySelector('select[name="unit"]') as HTMLSelectElement;
    qty.value = '500';
    unit.value = 'ML';
    const complete = () => button(dialog(), 'Confirm')!.click();
    complete();
    await flush();
    fixture.detectChanges();
    expect(toastText()).toContain('another device');
    expect(dialog().contains(qty)).toBe(true);
    expect(qty.value).toBe('500');
    expect(unit.value).toBe('ML');

    complete();
    await flush();
    expect(toastText()).toContain('Completed — logged to the journey.');
    const muts = calls.filter((c) => c.op === 'CompleteOccurrence');
    expect(muts[1]?.vars).toMatchObject({ input: { expectedRevision: 3 } });
  });

  it('snooze moves the card and keeps the original date visible', async () => {
    const snoozed = occurrence({
      currentDueDate: '2099-01-05',
      snoozedUntil: '2099-01-05',
    });
    stubFetch({
      Plants: plants(),
      TodayOverview: vi
        .fn()
        .mockResolvedValueOnce(overview([occurrence()]))
        .mockResolvedValue(overview([snoozed])),
      SnoozeOccurrence: {
        snoozeOccurrence: { occurrence: snoozed, problems: [] },
      },
    });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();

    button(fixture.nativeElement, 'Snooze')!.click();
    fixture.detectChanges();
    const until = dialog().querySelector('input[name="until"]') as HTMLInputElement;
    until.value = '2099-01-05';
    button(dialog(), 'Confirm')!.click();
    await flush();
    fixture.detectChanges();
    expect(toastText()).toContain('Snoozed to Jan 5, 2099');
    expect(textOf(fixture)).toContain('Snoozed to Jan 5, 2099 · originally');
  });

  it('shows the server error without claiming a connection failure or an empty garden', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              errors: [{ message: 'The care data could not be read.' }],
            }),
            { status: 200, headers: { 'content-type': 'application/json' } },
          ),
      ),
    );
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('The care data could not be read.');
    expect(textOf(fixture)).not.toContain('Could not reach the server');
    expect(button(fixture.nativeElement, 'Try the starter collection')).toBeFalsy();
  });

  it('load failure is an error state, not a fake empty day', async () => {
    stubFetch({ Plants: plants(), TodayOverview: 'network' });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Today failed to load');
    expect(textOf(fixture)).toContain('not an empty day');
    expect(button(fixture.nativeElement, 'Retry')).toBeTruthy();
  });

  it('a failed Plants read is an error state, never a starter CTA or zero garden', async () => {
    stubFetch({ Plants: 'network', TodayOverview: overview([occurrence()]) });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Today failed to load');
    expect(textOf(fixture)).not.toContain('Add your first plant');
    expect(button(fixture.nativeElement, 'Try the starter collection')).toBeFalsy();
  });

  it('401 marks the session expired instead of rendering an empty day', async () => {
    stubFetch({ Plants: plants(), TodayOverview: '401' });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    expect(TestBed.inject(SessionService).state()).toBe('anon');
    expect(textOf(fixture)).not.toContain('Nothing needs you right now');
  });

  it('empty sections take no space, and a quiet day is one line', async () => {
    const fixture = render({});
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Nothing needs you right now');
    for (const gone of ['Then', 'Coming up', 'Recently'])
      expect(textOf(fixture), gone).not.toContain(gone);
  });

  it('offers an AI suggestion as a job and opens it for review', async () => {
    const fixture = render({
      TodayOverview: overview([occurrence()]),
      SuggestionsPage: {
        suggestions: {
          items: [
            {
              id: 'sg-1',
              revision: 1,
              plantId: 'pl-1',
              runId: 'rn-1',
              kind: 'CARE',
              severity: 'MODERATE',
              status: 'PROPOSED',
              observation: 'Leaf tips show browning.',
              hypothesis: null,
              action: 'Check the leaf tips again in 7 days.',
              evidenceIds: ['ac-1'],
              missingFacts: [],
              createdAt: '2026-11-01T10:00:00Z',
              expiresAt: '2026-11-15T10:00:00Z',
              needsReview: false,
              acceptedTaskId: null,
              dismissReason: null,
            },
          ],
          pageInfo: { endCursor: null, hasNextPage: false },
        },
      },
    });
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Then');
    expect(textOf(fixture)).toContain('Your AI has an idea for Monstera');
    [...fixture.nativeElement.querySelectorAll('.then li button')][0].click();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Review the idea')!.click();
    fixture.detectChanges();
    expect(dialog().textContent).toContain('Check the leaf tips again in 7 days.');
    // No run manifest here: summarize the actual record count without guessing its type.
    expect(dialog().textContent).toContain('1 record');
    expect(dialog().querySelector('details')?.open).toBe(false);
  });

  const watching = (over: Partial<Watch> = {}) => ({ gardenWatch: watch(over) });

  it('puts one job forward, with the reason and the brief’s advice, and lists the rest', async () => {
    const fixture = render({ GardenWatch: watching() });
    await flush();
    fixture.detectChanges();
    const next = fixture.nativeElement.querySelector('.next') as HTMLElement;
    expect(next.querySelector('h2')!.textContent).toContain('Extreme heat today');
    expect(fixture.nativeElement.querySelector('.then').textContent).toContain('Water Fig');
    [...fixture.nativeElement.querySelectorAll('.then li button')][0].click();
    fixture.detectChanges();
    expect(next.querySelector('h2')!.textContent).toContain('Water Fig');
  });

  it('logs a watering in one tap without inventing an amount, and moves on', async () => {
    const calls = stubFetch({
      Plants: plants(),
      TodayOverview: overview(),
      GardenWatch: watching({ signals: [], photoChecks: [] }),
      RecordActivity: { recordActivity: { activity: { id: 'a' }, problems: [] } },
    });
    const fixture = TestBed.createComponent(TodayPage);
    fixture.detectChanges();
    await flush();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Mark watered')!.click();
    await flush();
    await flush();
    fixture.detectChanges();
    expect(calls.find((c) => c.op === 'RecordActivity')!.vars['input']).toEqual({
      plantId: 'p1',
      kind: 'WATER',
      occurredAt: expect.any(String),
    });
    expect(textOf(fixture)).not.toContain('Water Fig');
  });

  it('keeps the job when the server refuses the watering', async () => {
    const fixture = render({
      GardenWatch: watching({ signals: [], photoChecks: [] }),
      RecordActivity: { recordActivity: { problems: [{ message: 'Not allowed.' }] } },
    });
    await flush();
    fixture.detectChanges();
    button(fixture.nativeElement, 'Mark watered')!.click();
    await flush();
    fixture.detectChanges();
    expect(toastText()).toContain('Not allowed.');
    expect(textOf(fixture)).toContain('Water Fig');
  });

  it('remembers a skipped setup step', async () => {
    const bare = watching({
      weatherState: 'NOT_CONFIGURED',
      days: [],
      signals: [],
      watering: [],
      photoChecks: [],
    });
    const first = render({ GardenWatch: bare });
    await flush();
    first.detectChanges();
    expect(textOf(first)).toContain('Tell Canopy where your garden is');
    button(first.nativeElement, 'Skip this')!.click();
    first.detectChanges();
    expect(textOf(first)).not.toContain('Tell Canopy where your garden is');
    first.destroy();
    const again = render({ GardenWatch: bare });
    await flush();
    again.detectChanges();
    expect(textOf(again)).not.toContain('Tell Canopy where your garden is');
  });

  it('asks the shared assistant about the job in hand', async () => {
    const fixture = render({ GardenWatch: watching() });
    await flush();
    fixture.detectChanges();
    const ask = vi.spyOn(TestBed.inject(GardenAssistant), 'ask');
    button(fixture.nativeElement, 'Ask about this')!.click();
    expect(ask.mock.calls[0][0]).toContain('Extreme heat today');
  });

  it('keeps the day when the garden watch cannot load', async () => {
    const fixture = render({ TodayOverview: overview([occurrence()]), GardenWatch: 'network' });
    await flush();
    fixture.detectChanges();
    expect(textOf(fixture)).toContain('Weather, soil and photos could not be read.');
    expect(textOf(fixture)).toContain('Water: Monstera');
  });
});
