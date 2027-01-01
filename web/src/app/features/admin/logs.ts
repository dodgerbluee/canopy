import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { AccountsClient, type LogEntry } from '../../core/auth/accounts';

const LEVELS = [
  { value: 'DEBUG', label: 'Everything', none: 'No messages' },
  { value: 'WARN', label: 'Warnings', none: 'No warnings or errors' },
  { value: 'ERROR', label: 'Errors', none: 'No errors' },
];
const REFRESH_MS = 2000;

/** The web server's newest messages. They live in its memory, so a restart
 * clears them, and the background worker keeps its own. */
@Component({
  selector: 'admin-logs',
  imports: [DatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="logs-h">
    <div class="section-head">
      <div>
        <h2 id="logs-h">Logs</h2>
        <p class="caption">
          Recent messages from the web server since it last started. The background worker’s are in
          its container log.
        </p>
      </div>
    </div>
    <div class="tools">
      <div class="segmented" role="group" aria-label="Show">
        @for (l of levels; track l.value) {
          <button type="button" [attr.aria-pressed]="level() === l.value" (click)="show(l.value)">
            {{ l.label }}
          </button>
        }
      </div>
      <span class="caption num">{{ count() }}</span>
      <button type="button" class="btn" (click)="live.set(!live())">
        {{ live() ? 'Pause' : 'Resume' }}
      </button>
    </div>
    @if (error()) {
      <p class="field-error" role="alert">
        {{ error() }} <button type="button" class="btn" (click)="load()">Retry</button>
      </p>
    }
    @if (entries(); as list) {
      <ol class="plain-list" aria-label="Log messages, newest first">
        @for (e of list; track $index) {
          <li>
            <span class="when num">{{ e.time | date: 'MMM d, HH:mm:ss' }}</span>
            <span class="badge" [class.badge-bad]="e.level === 'ERROR'">{{ e.level }}</span>
            <div>
              <strong>{{ e.message }}</strong>
              @if (e.detail) {
                <p>{{ e.detail }}</p>
              }
            </div>
          </li>
        } @empty {
          <li>
            <p>{{ none() }} since the app started.</p>
          </li>
        }
      </ol>
    } @else if (!error()) {
      <p class="caption" role="status">Loading logs…</p>
    }
  </section>`,
  styles: `
    .tools {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: var(--sp-3);
      padding: var(--sp-4) 0;
    }
    .tools .caption {
      flex: 1;
    }
    li {
      display: grid;
      grid-template-columns: 120px 64px minmax(0, 1fr);
      gap: var(--sp-1) var(--sp-3);
      align-items: start;
      padding: var(--sp-3) 0;
      border-top: 1px solid var(--border-decorative);
      font-size: var(--fs-small);
      line-height: var(--lh-small);
    }
    li > p {
      grid-column: 1 / -1;
      margin: 0;
    }
    .badge {
      justify-self: start;
    }
    .when,
    li div p {
      color: var(--text-muted);
      font-size: var(--fs-caption);
    }
    li div {
      min-width: 0;
      overflow-wrap: anywhere;
    }
    li div p {
      margin: 2px 0 0;
      white-space: pre-line;
    }
    @media (max-width: 600px) {
      li {
        grid-template-columns: auto minmax(0, 1fr);
      }
      li div {
        grid-column: 1 / -1;
      }
    }
  `,
})
export class AdminLogs {
  private readonly api = inject(AccountsClient);
  protected readonly levels = LEVELS;
  readonly level = signal('DEBUG');
  readonly live = signal(true);
  readonly entries = signal<LogEntry[] | null>(null);
  readonly error = signal('');
  private request = 0;
  protected readonly none = computed(() => LEVELS.find((l) => l.value === this.level())?.none);
  protected readonly count = computed(() => {
    const n = this.entries()?.length ?? 0;
    return n >= 500 ? 'Newest 500' : `${n} ${n === 1 ? 'message' : 'messages'}`;
  });

  constructor() {
    void this.load();
    const timer = setInterval(() => {
      if (this.live() && !this.error() && !document.hidden) void this.load();
    }, REFRESH_MS);
    inject(DestroyRef).onDestroy(() => {
      clearInterval(timer);
      this.request++;
    });
  }
  show(level: string): void {
    this.level.set(level);
    void this.load();
  }
  async load(): Promise<void> {
    const n = ++this.request;
    this.error.set('');
    try {
      const d = await this.api.request<{ entries: LogEntry[] }>('logs?level=' + this.level());
      if (n === this.request) this.entries.set(d.entries);
    } catch (e) {
      if (n === this.request) this.error.set((e as Error).message);
    }
  }
}
