import { ChangeDetectionStrategy, Component, computed, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';

export interface TrendPoint {
  at: string;
  value: number;
}
const W = 640;
const H = 200;
const PAD = { left: 54, right: 12, top: 12, bottom: 26 };
/** Longer than this without a reading is drawn as a break, never a guess. */
const GAP_MS = 3 * 3600_000;

/**
 * One percentage series over time, with an optional comfortable range.
 * Pointer and arrow keys read exact values; the same data is available as a
 * daily table, so nothing depends on seeing the line.
 */
@Component({
  selector: 'ui-trend-chart',
  imports: [DatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (points().length > 1) {
      <figure>
        <div class="readout num" aria-live="polite">
          @if (active(); as p) {
            <strong>{{ p.value.toFixed(0) }}%</strong> {{ p.at | date: 'EEE, MMM d, h:mm a' }}
          } @else {
            <span>{{ summary() }}</span>
          }
        </div>
        <svg
          [attr.viewBox]="'0 0 ' + w + ' ' + h"
          role="img"
          tabindex="0"
          [attr.aria-label]="label() + '. ' + summary() + ' Use the arrow keys to read values.'"
          (pointermove)="move($event)"
          (pointerdown)="move($event)"
          (pointerleave)="index.set(null)"
          (blur)="index.set(null)"
          (keydown)="key($event)"
        >
          @if (band(); as b) {
            <rect
              class="band"
              [attr.x]="pad.left"
              [attr.width]="plotW"
              [attr.y]="b.y"
              [attr.height]="b.h"
            />
            <text class="tick" [attr.x]="w - pad.right - 4" [attr.y]="b.y + 14" text-anchor="end">
              comfortable
            </text>
          }
          @for (t of ticks(); track t.value) {
            <line
              class="grid"
              [attr.x1]="pad.left"
              [attr.x2]="w - pad.right"
              [attr.y1]="t.y"
              [attr.y2]="t.y"
            />
            <text class="tick" [attr.x]="pad.left - 8" [attr.y]="t.y + 4" text-anchor="end">
              {{ t.value }}%
            </text>
          }
          @for (d of days(); track d.x) {
            <text class="tick" [attr.x]="d.x" [attr.y]="h - 6" text-anchor="middle">
              {{ d.at | date: d.format }}
            </text>
          }
          <path class="line" [attr.d]="path()" />
          @if (marker(); as m) {
            <line
              class="cross"
              [attr.x1]="m.x"
              [attr.x2]="m.x"
              [attr.y1]="pad.top"
              [attr.y2]="h - pad.bottom"
            />
            <circle class="dot" [attr.cx]="m.x" [attr.cy]="m.y" r="5" />
          }
        </svg>
        <details>
          <summary>Show as a table</summary>
          <div class="table-scroll">
            <table>
              <caption class="visually-only">
                {{
                  label()
                }}
                by day
              </caption>
              <thead>
                <tr>
                  <th scope="col">Day</th>
                  <th scope="col">Lowest</th>
                  <th scope="col">Highest</th>
                  <th scope="col">Last</th>
                </tr>
              </thead>
              <tbody>
                @for (r of table(); track r.day) {
                  <tr>
                    <th scope="row">{{ r.at | date: 'EEE, MMM d' }}</th>
                    <td class="num">{{ r.low.toFixed(0) }}%</td>
                    <td class="num">{{ r.high.toFixed(0) }}%</td>
                    <td class="num">{{ r.last.toFixed(0) }}%</td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        </details>
      </figure>
    } @else {
      <p class="caption">The trend appears after a few readings.</p>
    }
  `,
  styles: `
    :host {
      display: block;
      min-width: 0;
    }
    figure {
      margin: 0;
    }
    .readout {
      min-height: 24px;
      font-size: var(--fs-small);
      color: var(--text-muted);
    }
    .readout strong {
      color: var(--text-primary);
      font-size: var(--fs-body);
    }
    svg {
      display: block;
      width: 100%;
      height: auto;
      touch-action: pan-y;
    }
    .line {
      fill: none;
      stroke: var(--accent);
      stroke-width: 2;
      stroke-linejoin: round;
      stroke-linecap: round;
      vector-effect: non-scaling-stroke;
    }
    .band {
      fill: var(--surface-raised);
    }
    .grid {
      stroke: var(--border-decorative);
      stroke-width: 1;
    }
    .cross {
      stroke: var(--border);
      stroke-width: 1;
    }
    .dot {
      fill: var(--accent);
      stroke: var(--surface-base);
      stroke-width: 2;
    }
    .tick {
      fill: var(--text-muted);
      font-size: var(--fs-caption);
    }
    summary {
      cursor: pointer;
      font-size: var(--fs-small);
      min-height: 32px;
      align-content: center;
    }
    .table-scroll {
      max-height: 280px;
      overflow: auto;
    }
    table {
      width: 100%;
      border-collapse: collapse;
      font-size: var(--fs-small);
    }
    th,
    td {
      text-align: left;
      padding: var(--sp-2);
      border-bottom: 1px solid var(--border-decorative);
      font-weight: 400;
    }
    thead th {
      font-weight: 700;
    }
    @media (max-width: 600px) {
      .tick {
        font-size: var(--fs-h3);
      }
    }
  `,
})
export class UiTrendChart {
  readonly points = input.required<TrendPoint[]>();
  readonly label = input.required<string>();
  readonly low = input<number | null>(null);
  readonly high = input<number | null>(null);
  protected readonly w = W;
  protected readonly h = H;
  protected readonly pad = PAD;
  protected readonly plotW = W - PAD.left - PAD.right;
  protected readonly index = signal<number | null>(null);

  private readonly scale = computed(() => {
    const rows = this.points();
    const t0 = Date.parse(rows[0].at);
    const t1 = Math.max(Date.parse(rows[rows.length - 1].at), t0 + 1);
    let min = this.low() ?? 100;
    let max = this.high() ?? 0;
    for (const r of rows) {
      min = Math.min(min, r.value);
      max = Math.max(max, r.value);
    }
    min = Math.max(0, Math.floor((min - 5) / 10) * 10);
    max = Math.min(100, Math.ceil((max + 5) / 10) * 10);
    if (max === min) max = min + 10;
    const plotH = H - PAD.top - PAD.bottom;
    return {
      t0,
      t1,
      min,
      max,
      x: (at: number) => PAD.left + ((at - t0) / (t1 - t0)) * this.plotW,
      y: (v: number) => PAD.top + (1 - (v - min) / (max - min)) * plotH,
    };
  });
  protected readonly path = computed(() => {
    const s = this.scale();
    let out = '';
    let last = 0;
    for (const p of this.points()) {
      const at = Date.parse(p.at);
      out += `${!last || at - last > GAP_MS ? 'M' : 'L'}${s.x(at).toFixed(1)} ${s.y(p.value).toFixed(1)}`;
      last = at;
    }
    return out;
  });
  protected readonly band = computed(() => {
    const low = this.low();
    const high = this.high();
    if (low === null || high === null) return null;
    const s = this.scale();
    const top = s.y(Math.min(high, s.max));
    return { y: top, h: Math.max(0, s.y(Math.max(low, s.min)) - top) };
  });
  protected readonly ticks = computed(() => {
    const s = this.scale();
    const step = s.max - s.min > 50 ? 20 : 10;
    const out: { value: number; y: number }[] = [];
    for (let v = Math.ceil(s.min / step) * step; v <= s.max; v += step)
      out.push({ value: v, y: s.y(v) });
    return out;
  });
  protected readonly days = computed(() => {
    const s = this.scale();
    const short = s.t1 - s.t0 < 36 * 3600_000;
    return [0.08, 0.36, 0.64, 0.92].map((f) => {
      const at = s.t0 + (s.t1 - s.t0) * f;
      return { x: s.x(at), at, format: short ? 'h a' : 'MMM d' };
    });
  });
  protected readonly active = computed(() => {
    const i = this.index();
    return i === null ? null : (this.points()[i] ?? null);
  });
  protected readonly marker = computed(() => {
    const p = this.active();
    const s = this.scale();
    return p ? { x: s.x(Date.parse(p.at)), y: s.y(p.value) } : null;
  });
  protected readonly summary = computed(() => {
    const v = this.points().map((p) => p.value);
    return `Now ${v[v.length - 1].toFixed(0)}%, between ${Math.min(...v).toFixed(0)}% and ${Math.max(...v).toFixed(0)}% in this period.`;
  });
  protected readonly table = computed(() => {
    const rows = new Map<
      string,
      { day: string; at: string; low: number; high: number; last: number }
    >();
    for (const p of this.points()) {
      const d = new Date(p.at);
      const day = `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
      const r = rows.get(day);
      if (!r) rows.set(day, { day, at: p.at, low: p.value, high: p.value, last: p.value });
      else {
        r.low = Math.min(r.low, p.value);
        r.high = Math.max(r.high, p.value);
        r.last = p.value;
      }
    }
    return [...rows.values()].reverse();
  });

  protected move(e: PointerEvent): void {
    const box = (e.currentTarget as SVGElement).getBoundingClientRect();
    if (!box.width) return;
    const s = this.scale();
    const x = ((e.clientX - box.left) / box.width) * W;
    const at = s.t0 + ((x - PAD.left) / this.plotW) * (s.t1 - s.t0);
    const rows = this.points();
    let best = 0;
    for (let i = 1; i < rows.length; i++)
      if (Math.abs(Date.parse(rows[i].at) - at) < Math.abs(Date.parse(rows[best].at) - at))
        best = i;
    this.index.set(best);
  }
  protected key(e: KeyboardEvent): void {
    const last = this.points().length - 1;
    const now = this.index() ?? last;
    const step = Math.max(1, Math.round(last / 40));
    const next: Record<string, number | null> = {
      ArrowLeft: Math.max(0, now - step),
      ArrowRight: Math.min(last, now + step),
      Home: 0,
      End: last,
      Escape: null,
    };
    if (!(e.key in next)) return;
    e.preventDefault();
    this.index.set(next[e.key]);
  }
}
