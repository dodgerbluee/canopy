import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { PhotoChecksDocument, type WaterNeed } from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { resultData } from '../calendar/calendar-data';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiToasts } from '../../ui/toast';
import { GardenAssistant } from '../assistant/garden-assistant';
import type { ChatPhoto } from '../assistant/garden-conversation';
import { FreshPhotos } from '../capture/fresh-photos';
import { GardenTimePipe } from './garden-time';
import { GardenWatchStore } from './garden-watch.store';
import { PhotoFinding } from './photo-finding';
import { SoilCard } from './soil-card';
import {
  VERDICT,
  WATER,
  needsWaterCare,
  openFindings,
  type Outlook,
  type PhotoCheck,
} from './watch-data';

/** One plant's watering outlook, its probes and its latest photo check. */
@Component({
  selector: 'plant-watch',
  imports: [FormsModule, GardenTimePipe, PhotoFinding, SoilCard, UiEntryDialog, UiIcon],
  providers: [GardenWatchStore],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./watch.css', './plant-watch.css'],
  template: `@if (outlook(); as o) {
      <section class="card plant-outlook" aria-labelledby="po-h">
        <div>
          <h2 id="po-h">
            Watering
            <span class="tone-label" [attr.data-tone]="labels[o.state].tone">{{
              labels[o.state].label
            }}</span>
          </h2>
          <p>{{ o.reason }}</p>
        </div>
        @if (needs(o)) {
          <button
            type="button"
            class="btn btn-primary"
            [disabled]="store.watering() !== null || store.watered().has(o.plantId)"
            (click)="store.water(o)"
          >
            {{
              store.watered().has(o.plantId)
                ? 'Logged'
                : store.watering()
                  ? 'Saving…'
                  : 'Mark watered'
            }}
          </button>
        }
        <button type="button" class="btn" (click)="assistant.ask()">
          <ui-icon name="sparkles" [size]="16" /> Ask about this plant
        </button>
        <div class="needs">
          <p>
            Water need: {{ o.waterNeed.toLowerCase()
            }}{{ o.waterNeedChoice ? '' : ' (automatic)' }} · {{ frostLabel(o) }}
          </p>
          <button type="button" class="btn btn-ghost" (click)="editNeeds(o)">Edit needs</button>
        </div>
      </section>
      <ui-entry-dialog
        #entry
        [open]="editing()"
        title="What this plant needs"
        description="Canopy uses these for watering advice and frost warnings."
        size="compact"
        [busy]="saving()"
        (dismissed)="editing.set(false)"
      >
        <form class="form" (ngSubmit)="save(o)">
          <label for="need-water"
            >Water need<select
              id="need-water"
              class="input"
              name="need"
              [(ngModel)]="need"
              [disabled]="saving()"
            >
              <option value="">Automatic, from the plant’s name</option>
              <option value="LOW">Low: happy to dry out</option>
              <option value="MEDIUM">Average</option>
              <option value="HIGH">High: likes steady moisture</option>
            </select></label
          >
          <label for="need-frost"
            >Frost<select
              id="need-frost"
              class="input"
              name="frost"
              [(ngModel)]="frost"
              [disabled]="saving()"
            >
              <option value="">Automatic, from the plant’s name</option>
              <option value="yes">Tender: bring in or cover</option>
              <option value="no">Hardy: can stay out</option>
            </select></label
          >
          @if (problem()) {
            <p role="alert" class="field-error">{{ problem() }}</p>
          }
          <div class="form-actions">
            <button type="button" class="btn" [disabled]="saving()" (click)="entry.requestClose()">
              Cancel
            </button>
            <button type="submit" class="btn btn-primary" [disabled]="saving()">
              {{ saving() ? 'Saving…' : 'Save needs' }}
            </button>
          </div>
        </form>
      </ui-entry-dialog>
    }
    @if (sensors().length || checks().length || waiting()) {
      <div class="plant-evidence">
        @for (s of sensors(); track s.id) {
          <soil-card [sensor]="s" [timezone]="zone()" />
        }
        @if (waiting()) {
          <p class="card" role="status">Checking this photo…</p>
        }
        @for (c of checks(); track c.id) {
          <photo-finding
            [check]="c"
            [timezone]="zone()"
            [showPlant]="false"
            (dismissed)="store.dismiss($event)"
            (recheck)="store.recheck($event)"
          />
        }
      </div>
    }
    @if (earlier().length) {
      <details class="card story">
        <summary>Earlier photo checks ({{ earlier().length }})</summary>
        <ol>
          @for (c of earlier(); track c.id) {
            <li>
              <time class="caption" [attr.datetime]="c.createdAt">{{
                c.createdAt | gardenTime: zone() : 'date'
              }}</time>
              <span class="tone-label" [attr.data-tone]="verdicts[c.verdict!].tone">{{
                verdicts[c.verdict!].label
              }}</span>
              <span>{{ c.headline }}{{ c.dismissed ? ' (handled)' : '' }}</span>
            </li>
          }
        </ol>
      </details>
    }`,
})
export class PlantWatch {
  readonly plantId = input.required<string>();
  readonly photo = input<ChatPhoto | null>(null);
  protected readonly assistant = inject(GardenAssistant);
  protected readonly store = inject(GardenWatchStore);
  private readonly gql = inject(GraphQLClient);
  protected readonly labels = WATER;
  protected readonly verdicts = VERDICT;
  private readonly history = signal<PhotoCheck[]>([]);
  protected readonly saving = signal(false);
  protected readonly editing = signal(false);
  private readonly entry = viewChild<UiEntryDialog>('entry');
  private readonly toasts = inject(UiToasts);
  protected readonly problem = signal('');
  protected need: WaterNeed | '' = '';
  protected frost: '' | 'yes' | 'no' = '';
  protected readonly needs = needsWaterCare;
  protected readonly outlook = computed(
    () => this.store.watch()?.watering.find((o) => o.plantId === this.plantId()) ?? null,
  );
  /** Its own probes, or the bed probe its outlook relies on. */
  protected readonly sensors = computed(() => {
    const used = this.outlook()?.sensorId;
    return (this.store.watch()?.sensors ?? []).filter(
      (s) => s.plantId === this.plantId() || s.id === used,
    );
  });
  protected readonly zone = computed(() => this.store.watch()?.timezone ?? null);
  protected readonly checks = computed(() =>
    openFindings(this.store.watch()?.photoChecks ?? [], this.plantId()),
  );
  private readonly fresh = inject(FreshPhotos);
  /** A photo just added here whose check has not been queued yet. */
  protected readonly waiting = computed(() =>
    this.store.awaiting().some((p) => p.plantId === this.plantId()),
  );
  /** The story behind the open findings, newest first. */
  protected readonly earlier = computed(() => {
    const shown = new Set(this.checks().map((c) => c.id));
    return this.history().filter((c) => c.state === 'READY' && c.verdict && !shown.has(c.id));
  });
  constructor() {
    const abort = new AbortController();
    let told = '';
    inject(DestroyRef).onDestroy(() => {
      abort.abort();
      this.assistant.leave(told);
    });
    // While this plant is on screen, a question to the assistant is about it.
    effect(() => {
      const o = this.outlook();
      if (!o) return;
      told = o.plantId;
      this.assistant.subject.set({
        plantId: o.plantId,
        plantName: o.plantName,
        photo: this.photo(),
        photoProblem: this.store.watch()?.settings.photoUnavailableReason ?? null,
      });
    });
    effect(() => {
      this.fresh.photos().length; // read now, and again as soon as a photo arrives
      untracked(() => void this.store.load());
    });
    // A new or handled finding moves the older ones down.
    const shown = computed(() =>
      this.checks()
        .map((c) => c.id + c.state)
        .join(),
    );
    effect(() => {
      const plantId = this.plantId();
      shown();
      untracked(() => void this.loadHistory(plantId, abort.signal));
    });
  }
  /** Something was logged elsewhere on the page. */
  refresh(): void {
    void this.store.load();
  }
  private async loadHistory(plantId: string, abort: AbortSignal): Promise<void> {
    try {
      const d = resultData(await this.gql.query(PhotoChecksDocument, { plantId }, abort));
      if (!abort.aborted && plantId === this.plantId()) this.history.set(d.photoChecks ?? []);
    } catch {
      // The latest finding still shows; its history is extra.
    }
  }
  protected frostLabel(o: Outlook): string {
    if (o.frostTender === null) return 'frost: not set';
    return o.frostTender ? 'frost-tender' : 'frost-hardy';
  }
  protected editNeeds(o: Outlook): void {
    this.need = o.waterNeedChoice ?? '';
    this.frost = o.frostTenderChoice === null ? '' : o.frostTenderChoice ? 'yes' : 'no';
    this.problem.set('');
    this.editing.set(true);
  }
  protected async save(o: Outlook): Promise<void> {
    if (this.saving()) return;
    this.saving.set(true);
    const problem = await this.store.savePlant({
      plantId: o.plantId,
      waterNeed: this.need || null,
      frostTender: this.frost === '' ? null : this.frost === 'yes',
      expectedRevision: o.settingsRevision,
    });
    this.problem.set(problem);
    if (!problem) {
      this.entry()?.markPristine();
      this.editing.set(false);
      this.toasts.ok('Saved. The outlook now uses it.');
    }
    this.saving.set(false);
  }
}
