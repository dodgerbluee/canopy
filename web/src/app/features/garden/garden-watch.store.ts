import { requestId } from '../../core/request-id';
import { Injectable, OnDestroy, computed, inject, signal } from '@angular/core';
import {
  DismissPhotoCheckDocument,
  GardenWatchDocument,
  RecordActivityDocument,
  RequestGardenBriefDocument,
  RequestPhotoCheckDocument,
  SavePlantWatchDocument,
  type SavePlantWatchInput,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiToasts } from '../../ui/toast';
import { FreshPhotos } from '../capture/fresh-photos';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems, type Outlook, type Watch } from './watch-data';

/** Provided per page, so two screens never share a half-finished request. */
@Injectable()
export class GardenWatchStore implements OnDestroy {
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly fresh = inject(FreshPhotos);
  private readonly abort = new AbortController();
  private timer?: ReturnType<typeof setTimeout>;
  /** How many quick looks the current wait has had; each is later than the last. */
  private looks = 0;
  private waitingFor = '';
  readonly watch = signal<Watch | null>(null);
  readonly error = signal('');
  readonly asking = signal(false);
  readonly watering = signal<string | null>(null);
  /** Plants logged from this screen: the outlook catches up on the next sensor reading. */
  readonly watered = signal<ReadonlySet<string>>(new Set());
  readonly busyAI = computed(
    () =>
      !!this.watch()?.briefPending ||
      !!this.watch()?.photoChecks.some((c) => c.state === 'PENDING' || c.state === 'RUNNING'),
  );
  /** New photos whose check has not been queued yet. */
  readonly awaiting = computed(() => {
    const w = this.watch();
    if (!w?.settings.photoChecksActive || w.settings.photoUnavailableReason) return [];
    const known = new Set(w.photoChecks.map((c) => c.photoId));
    return this.fresh.photos().filter((p) => !known.has(p.photoId));
  });

  ngOnDestroy(): void {
    this.abort.abort();
    clearTimeout(this.timer);
  }
  async load(): Promise<void> {
    clearTimeout(this.timer);
    try {
      const d = resultData(await this.gql.query(GardenWatchDocument, {}, this.abort.signal));
      if (this.abort.signal.aborted) return;
      this.watch.set(d.gardenWatch);
      this.error.set('');
    } catch (e) {
      if (this.abort.signal.aborted) return;
      this.error.set(message(e, 'Garden watch could not be loaded.'));
    }
    this.fresh.prune();
    clearTimeout(this.timer); // two overlapping reads keep one timer
    this.timer = setTimeout(() => void this.load(), this.pause());
  }
  /** Soil and briefs change while the page is open. Work in progress is looked
   * at sooner, then less and less often, so a stuck model is not hammered. */
  private pause(): number {
    const w = this.watch();
    const waiting = [
      ...this.awaiting().map((p) => p.photoId),
      ...(w?.photoChecks ?? [])
        .filter((c) => c.state === 'PENDING' || c.state === 'RUNNING')
        .map((c) => c.photoId),
      ...(w?.briefPending ? ['brief'] : []),
      ...(w?.weatherState === 'WAITING' ? ['weather'] : []),
    ]
      .sort()
      .join();
    if (!waiting) return 300_000;
    this.looks = waiting === this.waitingFor ? this.looks + 1 : 0;
    this.waitingFor = waiting;
    return Math.min(60_000, 3_000 * 1.35 ** this.looks);
  }
  async requestBrief(): Promise<void> {
    if (this.asking()) return;
    this.asking.set(true);
    try {
      const r = resultData(
        await this.gql.mutate(RequestGardenBriefDocument, {}, this.abort.signal),
      );
      throwProblems(r.requestGardenBrief.problems);
      await this.load();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.toasts.error(message(e, 'The brief could not be requested.'));
    } finally {
      this.asking.set(false);
    }
  }
  /** One tap. The amount stays unknown rather than invented. */
  async water(o: Outlook): Promise<void> {
    if (this.watering()) return;
    this.watering.set(o.plantId);
    try {
      const r = resultData(
        await this.gql.mutate(
          RecordActivityDocument,
          {
            input: { plantId: o.plantId, kind: 'WATER', occurredAt: new Date().toISOString() },
            clientMutationId: `${requestId()}:watch-water`,
          },
          this.abort.signal,
        ),
      );
      throwProblems(r.recordActivity.problems);
      this.watered.update((s) => new Set(s).add(o.plantId));
      this.toasts.ok(`${o.plantName} watered. Logged to its journal.`);
      await this.load();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.toasts.error(
          message(e, 'Watering was not saved. Check the journal before trying again.'),
        );
    } finally {
      this.watering.set(null);
    }
  }
  /** Returns the problem to show beside the form, or an empty string. */
  async savePlant(input: SavePlantWatchInput): Promise<string> {
    try {
      const r = resultData(
        await this.gql.mutate(SavePlantWatchDocument, { input }, this.abort.signal),
      );
      throwProblems(r.savePlantWatch.problems);
      await this.load();
      return '';
    } catch (e) {
      return this.abort.signal.aborted ? '' : message(e, 'These needs were not saved.');
    }
  }
  async dismiss(id: string): Promise<void> {
    try {
      const r = resultData(
        await this.gql.mutate(DismissPhotoCheckDocument, { id }, this.abort.signal),
      );
      throwProblems(r.dismissPhotoCheck.problems);
      await this.load();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.toasts.error(message(e, 'That finding could not be dismissed.'));
    }
  }
  async recheck(photoId: string): Promise<void> {
    try {
      const r = resultData(
        await this.gql.mutate(RequestPhotoCheckDocument, { photoId }, this.abort.signal),
      );
      throwProblems(r.requestPhotoCheck.problems);
      await this.load();
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.toasts.error(message(e, 'The photo could not be checked.'));
    }
  }
}
