import { requestId } from '../../core/request-id';
import { unanswered } from '../../core/graphql/unanswered';
import {
  ChangeDetectionStrategy,
  Component,
  OnDestroy,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { Router, RouterLink } from '@angular/router';
import {
  CompleteOccurrenceDocument,
  CreatePlantDocument,
  PlantsDocument,
  SnoozeOccurrenceDocument,
  SuggestionsPageDocument,
  TodayOverviewDocument,
  type PlantFieldsFragment,
  type SuggestionFieldsFragment,
  type TodayOverviewQuery,
} from '@canopy/contracts';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient, type GqlResult } from '../../core/graphql/client';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiPhoto } from '../../ui/photo';
import { UiSkeleton } from '../../ui/skeleton';
import { UiToasts } from '../../ui/toast';
import { STARTER_PLANTS, starterKey } from '../collection/starter';
import { conflictNote, type PayloadProblem } from '../collection/shared';
import { UpcomingPlantings } from '../planning/upcoming-plantings';
import { AssistantNote } from '../assistant/assistant-note';
import { GardenAssistant, promptsFor } from '../assistant/garden-assistant';
import { GardenWatchStore } from '../garden/garden-watch.store';
import { calmText, checked, names, rain, temp, wateredAfter } from '../garden/watch-data';
import { buildJobs, type Job } from './jobs';
import { RainPanel } from './rain-panel';
import { InsightSuggestionCard } from '../insights/suggestion-card';
import {
  dueNote,
  isCheck,
  localToday,
  offsetDate,
  ruleLabel,
  unitsFor,
  type AgendaItem,
  careDay,
} from '../care/care-view';

type Overview = TodayOverviewQuery['todayOverview'];
type DueItem = Overview['dueTasks']['items'][number];

/**
 * Today answers one question: what needs me? Watering, scheduled care, photo
 * findings, warnings and AI ideas become one list in order of urgency, with
 * the first explained in full. Weather, totals and recent entries sit beside it. The whole composition is re-read after every mutation, so
 * a job disappears because the record says so, never because it was tapped.
 */
@Component({
  selector: 'today-page',
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    DatePipe,
    RouterLink,
    UiEntryDialog,
    UiIcon,
    UiPhoto,
    UiSkeleton,
    InsightSuggestionCard,
    RainPanel,
    AssistantNote,
    UpcomingPlantings,
  ],
  providers: [GardenWatchStore],
  templateUrl: './today.html',
  styleUrl: './today.css',
})
export class TodayPage implements OnDestroy {
  private readonly session = inject(SessionService);
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly router = inject(Router);
  private readonly abort = new AbortController();

  protected readonly today = localToday();
  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly data = signal<Overview | null>(null);
  protected readonly plantNames = signal(new Map<string, string>());
  /** the actual typed rows behind that name map — same read, no extra query */
  protected readonly plants = signal<PlantFieldsFragment[]>([]);
  /** Open AI suggestions; each becomes a job. */
  protected readonly openSuggestions = signal<SuggestionFieldsFragment[]>([]);
  protected readonly note = signal('');
  protected readonly idea = signal<SuggestionFieldsFragment | null>(null);
  protected readonly gw = inject(GardenWatchStore);
  private readonly assistant = inject(GardenAssistant);
  protected readonly prompts = promptsFor('today');
  protected readonly opting = signal(false);
  protected readonly busy = signal(false);
  protected readonly activeId = signal<string | null>(null);
  protected readonly mode = signal<'complete' | 'snooze'>('complete');
  /** the occurrence the modal is about, kept separately from the list rows so
   * the composition re-read while it is open can never drop the form's context */
  private readonly activeItem = signal<DueItem | null>(null);
  /** the shared entry dialog, so the host can drive its guard */
  private readonly entry = viewChild<UiEntryDialog>('entry');
  private readonly revs = new Map<string, number>();

  // Template-facing helpers (pure functions from care-view).
  protected readonly isCheck = isCheck;
  protected readonly dueNote = dueNote;
  protected readonly unitsFor = unitsFor;
  protected readonly ruleLabel = ruleLabel;
  protected readonly tomorrow = offsetDate(this.today, 1);
  /** Few people measure water. An unmeasured watering is logged without an amount. */
  protected quantityOptional(o: DueItem): boolean {
    return o.activityKind === 'WATER';
  }

  constructor() {
    void this.load();
    void this.gw.load();
  }

  ngOnDestroy(): void {
    this.abort.abort();
  }

  protected readonly plantCount = computed(() => this.plantNames().size);

  /** Notices read today, and setup steps the owner chose to skip. */
  private readonly read = signal<ReadonlySet<string>>(this.recall());
  /** The job brought forward from the list, if any. */
  private readonly picked = signal<string | null>(null);
  /** The garden's own day, which may not be this device's. */
  protected readonly day = computed(() => this.gw.watch()?.today ?? this.today);
  protected readonly jobs = computed<Job[]>(() =>
    buildJobs({
      watch: this.gw.watch(),
      due: (this.data()?.dueTasks.items as AgendaItem[] | undefined) ?? [],
      ideas: this.openSuggestions(),
      plantName: (id) => this.plantName(id),
      today: this.day(),
      watered: this.gw.watered(),
      seen: this.read(),
    }),
  );
  protected readonly current = computed<Job | null>(
    () => this.jobs().find((j) => j.key === this.picked()) ?? this.jobs()[0] ?? null,
  );
  protected readonly later = computed(() => this.jobs().filter((j) => j !== this.current()));
  protected readonly showAll = signal(false);
  protected readonly shown = computed(() =>
    this.showAll() || this.later().length <= 6 ? this.later() : this.later().slice(0, 5),
  );
  /** The next date of each kind of scheduled care. */
  protected readonly upcoming = computed(() => {
    const next = new Map<string, DueItem>();
    for (const o of this.data()?.dueTasks.items ?? []) {
      const key = `${o.plantId}:${o.ruleKey}`;
      if (o.currentDueDate > this.day() && !next.has(key)) next.set(key, o);
    }
    return [...next.values()].slice(0, 3);
  });

  /** Today and the six days after it. */
  protected readonly week = computed(() => {
    const w = this.gw.watch();
    return w?.weatherState === 'READY' ? w.days.filter((d) => d.day >= w.today).slice(0, 7) : [];
  });
  protected readonly units = computed(() => this.gw.watch()?.settings.units ?? 'IMPERIAL');
  protected readonly temp = temp;
  protected readonly rain = rain;
  protected readonly conditions = computed(() => this.data()?.conditions ?? null);
  protected readonly entries = computed(() => this.data()?.recentEntries.items ?? []);
  private readonly moreRows = signal(false);
  /** Counts of what was read; a plus says there is more. */
  protected readonly totals = computed(() => {
    const rows = this.plants();
    const plus = this.moreRows() ? '+' : '';
    const due = this.data()?.dueTasks;
    const places = new Set(rows.map((p) => p.currentContext?.location?.id).filter(Boolean));
    return {
      plants: rows.length + plus,
      due: (due?.items.length ?? 0) + (due?.pageInfo.hasNextPage ? '+' : ''),
      photos: rows.reduce((n, p) => n + (p.photoCount ?? 0), 0) + plus,
      places: places.size + plus,
    };
  });
  protected readonly faces = computed(() =>
    this.plants()
      .filter((p) => p.coverPhoto)
      .slice(0, 4),
  );

  private readonly brief = computed(() => {
    const w = this.gw.watch();
    return w?.brief && w.brief.day === w.today ? w.brief : null;
  });
  protected readonly headline = computed(() => {
    const w = this.gw.watch();
    const jobs = this.jobs().filter((j) => j.kind !== 'setup');
    if (!w && !this.gw.error()) return 'Checking on your garden…';
    if (jobs.length && this.brief()) return this.brief()!.headline;
    if (jobs.length) {
      const urgent = jobs.filter((j) => j.tone === 'act').length;
      if (urgent)
        return urgent === 1 ? 'One thing needs you today' : `${urgent} things need you today`;
      return jobs.length === 1 ? 'One small thing today' : `${jobs.length} small things today`;
    }
    if (this.jobs().length) return 'Let’s get your garden set up';
    const seen = w ? checked(w) : null;
    return seen?.weather || seen?.soil ? 'All quiet in the garden' : 'Nothing checked yet';
  });
  protected readonly summary = computed(() => {
    const w = this.gw.watch();
    if (!w) return '';
    const jobs = this.jobs().some((j) => j.kind !== 'setup');
    const brief = this.brief();
    if (brief && jobs) {
      const done = names(wateredAfter(w));
      return done ? `${brief.summary} (Written before you watered ${done}.)` : brief.summary;
    }
    if (w.briefPending) return 'Your AI is reading the garden. Its brief appears here shortly.';
    return w.seasonNote ?? '';
  });
  protected readonly calm = computed(() => {
    const w = this.gw.watch();
    return w ? calmText(w) : '';
  });
  /** Today's weather in a few words. */
  protected readonly sky = computed(() => {
    const w = this.gw.watch();
    if (!w || w.weatherState !== 'READY') return '';
    const ahead = w.days.filter((d) => d.day >= w.today);
    if (!ahead.length) return '';
    const u = w.settings.units;
    const wet = ahead.find((d) => (d.rainMm ?? 0) >= 1);
    const when = !wet
      ? 'no rain in sight'
      : wet.day === w.today
        ? `rain today, ${rain(wet.rainMm, u)}`
        : `rain ${new Date(`${wet.day}T00:00:00`).toLocaleDateString('en-US', { weekday: 'long' })}`;
    return `${temp(ahead[0].highC, u)} / ${temp(ahead[0].lowC, u)}, ${when}`;
  });

  protected photoOf(job: Job): string | null {
    if (job.photo) return `/api/media/${job.photo.assetId}/medium`;
    const cover = this.plants().find((p) => p.id === job.plantId)?.coverPhoto;
    return cover ? `/api/media/${cover.asset.id}/medium` : null;
  }
  protected pick(job: Job): void {
    this.picked.set(job.key);
    document.getElementById('next-h')?.scrollIntoView?.({ block: 'center' });
  }
  protected askWhy(job: Job): void {
    this.assistant.ask(
      `${job.title}. ${job.why} Why is that, and what exactly should I do?`.slice(0, 700),
    );
  }

  private seenKey(): string {
    return `canopy-seen:${this.session.info()?.workspaceId ?? ''}`;
  }
  private recall(): Set<string> {
    try {
      const kept = JSON.parse(localStorage.getItem(this.seenKey()) ?? '{}') as {
        day?: string;
        keys?: string[];
      };
      // A warning comes back tomorrow if it still holds; a skipped setup step does not.
      return new Set(
        (kept.keys ?? []).filter((k) => kept.day === this.today || k.startsWith('setup:')),
      );
    } catch {
      return new Set();
    }
  }
  protected seen(job: Job): void {
    this.read.update((s) => new Set(s).add(job.key));
    try {
      localStorage.setItem(
        this.seenKey(),
        JSON.stringify({ day: this.today, keys: [...this.read()] }),
      );
    } catch {
      // Private browsing: it stays read until the page is left.
    }
  }

  protected plantName(plantId: string): string {
    return this.plantNames().get(plantId) ?? 'unknown plant';
  }

  protected async reload(): Promise<void> {
    await this.load();
  }

  private async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    const [ov, plants] = await Promise.all([
      this.gql.query(TodayOverviewDocument, undefined, this.abort.signal),
      this.gql.query(PlantsDocument, { first: 100 }, this.abort.signal),
    ]);
    if (ov.kind === 'auth' || plants.kind === 'auth') {
      this.session.markExpired();
      return;
    }
    if (ov.kind !== 'ok' || !ov.data || plants.kind !== 'ok' || !plants.data) {
      // a failed Plants read is as fatal as a failed overview: without it the
      // page would render a starter CTA or a zero garden over a real day
      this.loadError.set(this.failureNote(ov, plants));
      this.loading.set(false);
      return;
    }
    this.data.set(ov.data.todayOverview);
    if (plants.kind === 'ok' && plants.data) {
      const rows = plants.data.plants.items;
      this.plants.set(rows);
      this.moreRows.set(plants.data.plants.pageInfo.hasNextPage);
      this.plantNames.set(new Map(rows.map((p) => [p.id, p.name])));
    }
    // Supplementary: a failed suggestions read leaves the day intact.
    void this.reloadSuggestions();
    this.loading.set(false);
  }

  /**
   * Load-failure diagnostics (UI03): when the server answered with a GraphQL
   * error envelope, show its first error message — the backend already
   * sanitizes these, and the live failure was invisible behind the generic
   * label. A real transport failure keeps the network fallback. This only
   * surfaces what the server said; it claims no root cause.
   */
  private failureNote(
    ...results: Array<Extract<GqlResult<unknown>, { kind: 'ok' | 'network' | 'aborted' }>>
  ): string {
    const first = results
      .map((r) => (r.kind === 'ok' ? (r.errors[0]?.message ?? '') : ''))
      .find((m) => m.trim() !== '');
    return first ? `${first} (server GraphQL error)` : 'Could not reach the server.';
  }

  /** Re-reads open suggestions; used on load and after
   * any accept/dismiss so the slot never shows stale rows. */
  protected onSuggestionChanged(msg: string): void {
    // a refused action's explanation lives here, not on the stale card:
    // the re-read below may remove that card entirely
    this.note.set(msg);
    this.idea.set(null);
    void this.reloadSuggestions();
  }
  protected async reloadSuggestions(): Promise<void> {
    const sugg = await this.gql.query(
      SuggestionsPageDocument,
      { first: 5, filter: { status: ['PROPOSED'] } },
      this.abort.signal,
    );
    if (sugg.kind === 'ok' && sugg.data) {
      this.openSuggestions.set(sugg.data.suggestions.items);
    }
  }

  /** One tap, unless the record needs an amount. */
  protected complete(o: DueItem): void {
    if (unitsFor(o.activityKind).length && !this.quantityOptional(o)) this.startComplete(o);
    else void this.confirmComplete(o, null);
  }

  protected startComplete(o: DueItem): void {
    this.activeId.set(o.id);
    this.activeItem.set(o);
    this.mode.set('complete');
  }

  protected startSnooze(o: DueItem): void {
    this.activeId.set(o.id);
    this.activeItem.set(o);
    this.mode.set('snooze');
  }

  /** The occurrence the modal is bound to. */
  protected entryItem(): DueItem | null {
    return this.activeItem();
  }

  protected entryTitle(): string {
    return this.mode() === 'snooze' ? 'Snooze care' : 'Record care';
  }

  protected entryDescription(): string {
    const o = this.activeItem();
    const what = o ? `${ruleLabel(o.ruleKey)} · ${this.plantName(o.plantId)}` : 'this task';
    return this.mode() === 'snooze'
      ? `Move ${what} to a later date — the original date stays on the card.`
      : `Log ${what} in the plan’s own words.`;
  }

  /** Cancel/X/Escape/backdrop all go through the shared dirty guard; the owner
   * clears the row state only once that guard resolves true. */
  protected onEntryDismissed(): void {
    this.activeId.set(null);
    this.activeItem.set(null);
    this.busy.set(false);
  }

  /** Cancel button: the shared guard decides, never a direct state clear. */
  protected requestCancel(): void {
    this.entry()?.requestClose();
  }

  /** A save landed: approve the draft as clean so the programmatic close that
   * follows is never answered with "discard changes?". */
  protected markEntryPristine(): void {
    this.entry()?.markPristine();
  }

  protected async confirmComplete(o: DueItem, el: HTMLFormElement | null): Promise<void> {
    if (this.busy()) return;
    const data = el ? Object.fromEntries(new FormData(el)) : {};
    const input: Record<string, unknown> = {
      occurrenceId: o.id,
      expectedRevision: this.revs.get(o.id) ?? 1,
    };
    const units = unitsFor(o.activityKind);
    if (el && units.length) {
      const qty = String(data['quantity'] ?? '').trim();
      if (qty || !this.quantityOptional(o)) {
        if (!/^\d+(\.\d+)?$/.test(qty)) {
          this.toasts.error('Enter the quantity as a number, like 2.5.');
          return;
        }
        input['quantity'] = qty;
        input['unit'] = data['unit'];
      }
    }
    this.busy.set(true);
    try {
      const res = await this.gql.mutate(CompleteOccurrenceDocument, {
        input,
        clientMutationId: `${requestId()}:complete-occurrence`,
      } as never);
      this.afterOp(
        o,
        res,
        'completeOccurrence',
        isCheck(o) ? 'Checked — logged to the journey.' : 'Completed — logged to the journey.',
      );
    } finally {
      this.busy.set(false);
    }
  }

  protected async confirmSnooze(o: DueItem, el: HTMLFormElement): Promise<void> {
    if (this.busy()) return;
    const until = String(Object.fromEntries(new FormData(el))['until'] ?? '');
    if (!/^\d{4}-\d{2}-\d{2}$/.test(until)) {
      this.toasts.error('Pick the date to snooze until.');
      return;
    }
    this.busy.set(true);
    try {
      const res = await this.gql.mutate(SnoozeOccurrenceDocument, {
        input: {
          occurrenceId: o.id,
          expectedRevision: this.revs.get(o.id) ?? 1,
          until,
        },
        clientMutationId: `${requestId()}:snooze-occurrence`,
      });
      this.afterOp(
        o,
        res,
        'snoozeOccurrence',
        `Snoozed to ${careDay(until)} — the original date stays on the card.`,
      );
    } finally {
      this.busy.set(false);
    }
  }

  private afterOp(
    o: DueItem,
    res: GqlResult<Record<string, { problems?: PayloadProblem[] } | null>>,
    field: string,
    okLabel: string,
  ): boolean {
    if (res.kind === 'auth') {
      this.toasts.error('Session expired — sign in again.');
      return false;
    }
    if (res.kind !== 'ok') {
      this.toasts.error('Could not reach the server. Nothing changed.');
      return false;
    }
    const silent = unanswered(res, field);
    if (silent) {
      this.toasts.error(silent);
      return false;
    }
    const problems = (res.data?.[field]?.problems ?? []) as PayloadProblem[];
    const conflict = problems.find((p) => p.code === 'CONFLICT');
    if (conflict) {
      // the modal stays mounted with the entered values and the corrected
      // revision, so the retry can happen at the current revision
      if (conflict.currentRevision != null) this.revs.set(o.id, conflict.currentRevision);
      this.toasts.error(conflictNote([conflict], 'This task'));
      return false;
    }
    if (problems.length > 0) {
      this.toasts.error(problems[0].message);
      return false;
    }
    this.revs.set(o.id, (this.revs.get(o.id) ?? 1) + 1);
    this.toasts.ok(okLabel);
    // the mutation landed: the form is no longer a draft, so closing it is
    // never answered with "discard changes?"
    this.markEntryPristine();
    this.activeId.set(null);
    this.activeItem.set(null);
    void this.gw.load();
    void this.load(); // re-read the whole composition — agenda and journal move together
    return true;
  }

  /** Opt-in starter set: idempotent per plant, so a retried click converges. */
  protected async optIn(): Promise<void> {
    if (this.opting()) return;
    this.opting.set(true);
    try {
      for (const s of STARTER_PLANTS) {
        const res = await this.gql.mutate(CreatePlantDocument, {
          input: {
            name: s.name,
            cultivar: s.cultivar,
            type: s.type,
            count: s.count,
            category: s.category,
          },
          clientMutationId: starterKey(s),
        });
        if (res.kind === 'auth') {
          this.session.markExpired();
          return;
        }
        if (res.kind !== 'ok') {
          this.toasts.error('Could not reach the server. The starter set was not completed.');
          return;
        }
        const silent = unanswered(res, 'createPlant');
        if (silent) {
          this.toasts.error(silent);
          return;
        }
        const problems = res.data?.createPlant?.problems ?? [];
        const blocking = problems.filter((p) => p.code !== 'IDEMPOTENCY_CONFLICT');
        if (blocking.length > 0) {
          this.toasts.error(`Starter set stopped at “${s.name}”: ${blocking[0].message}`);
          return;
        }
      }
      this.toasts.ok('Starter collection added — five trees and two groups');
      await this.router.navigate(['/plants']); // show what was added, as the root screen always has
    } finally {
      this.opting.set(false);
    }
  }
}
