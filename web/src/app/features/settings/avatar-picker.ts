import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
  ElementRef,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { AccountsClient, type GardenUser } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { UiAvatar } from '../../ui/avatar';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiToasts } from '../../ui/toast';

const FRAME = 256;
const OUTPUT = 512;

/** Your photo: pick a picture, frame it, done. The picture is cropped in the
 * browser, so only the small square is ever sent. */
@Component({
  selector: 'avatar-picker',
  imports: [FormsModule, UiAvatar, UiEntryDialog, UiIcon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<button
      type="button"
      class="face"
      [attr.aria-label]="user()?.avatar ? 'Change your photo' : 'Add your photo'"
      [disabled]="busy()"
      (click)="file.click()"
    >
      <ui-avatar [name]="user()?.displayName ?? ''" [src]="user()?.avatar ?? ''" [size]="72" />
      <span class="camera"><ui-icon name="camera" [size]="14" /></span>
    </button>
    <input
      #file
      type="file"
      accept="image/*"
      hidden
      aria-label="Photo file"
      (change)="choose(file)"
    />
    <ui-entry-dialog
      [open]="!!picture()"
      title="Frame your photo"
      description="Drag to move it, or use the arrow keys."
      size="compact"
      [busy]="busy()"
      [dirty]="false"
      (dismissed)="clear()"
    >
      <div class="form">
        <div
          #frame
          class="frame"
          tabindex="0"
          role="img"
          aria-label="Your photo in its round frame. Arrow keys move it."
          (pointerdown)="grab($event)"
          (pointermove)="drag($event)"
          (pointerup)="held = null"
          (pointercancel)="held = null"
          (keydown)="nudge($event)"
        >
          @if (picture(); as p) {
            <img
              [src]="p.src"
              alt=""
              draggable="false"
              [style.width.px]="p.width * scale()"
              [style.height.px]="p.height * scale()"
              [style.transform]="'translate(' + x() + 'px,' + y() + 'px)'"
            />
          }
        </div>
        <label for="avatar-zoom"
          >Zoom<input
            id="avatar-zoom"
            type="range"
            min="1"
            max="4"
            step="0.05"
            [ngModel]="zoom()"
            (ngModelChange)="setZoom($event)"
            [disabled]="busy()"
        /></label>
        @if (error()) {
          <p class="field-error" role="alert">{{ error() }}</p>
        }
        <div class="form-actions">
          <button type="button" class="btn" [disabled]="busy()" (click)="clear()">Cancel</button>
          <button type="button" class="btn btn-primary" [disabled]="busy()" (click)="save()">
            {{ busy() ? 'Saving…' : 'Use this photo' }}
          </button>
        </div>
      </div>
    </ui-entry-dialog>`,
  styles: `
    .face {
      position: relative;
      display: block;
      border-radius: 50%;
    }
    .face:focus-visible {
      border-radius: 50%;
    }
    .face:hover .camera {
      background: var(--control-hover);
    }
    .camera {
      position: absolute;
      right: -4px;
      bottom: -4px;
      display: grid;
      place-items: center;
      width: 28px;
      height: 28px;
      border: 2px solid var(--surface-canvas);
      border-radius: 50%;
      background: var(--control);
      color: var(--text-primary);
    }
    .frame {
      position: relative;
      justify-self: center;
      width: 256px;
      height: 256px;
      overflow: hidden;
      border-radius: 50%;
      background: var(--surface-raised);
      cursor: grab;
      touch-action: none;
      user-select: none;
    }
    .frame:active {
      cursor: grabbing;
    }
    .frame:focus-visible {
      border-radius: 50%;
    }
    .frame img {
      position: absolute;
      top: 0;
      left: 0;
      max-width: none;
      transform-origin: 0 0;
    }
    input[type='range'] {
      width: 100%;
      min-height: var(--control-height);
      accent-color: var(--accent);
    }
  `,
})
export class AvatarPicker {
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly toasts = inject(UiToasts);
  protected readonly user = computed(() => this.session.info()?.user);
  readonly picture = signal<HTMLImageElement | null>(null);
  readonly zoom = signal(1);
  readonly x = signal(0);
  readonly y = signal(0);
  readonly busy = signal(false);
  readonly error = signal('');
  protected held: { x: number; y: number } | null = null;
  /** Zoom 1 is the smallest size that still fills the frame. */
  protected readonly scale = computed(() => {
    const p = this.picture();
    return p ? (FRAME / Math.min(p.width, p.height)) * this.zoom() : 1;
  });

  constructor() {
    inject(DestroyRef).onDestroy(() => this.clear());
  }
  async choose(input: HTMLInputElement): Promise<void> {
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    const image = new Image();
    image.src = URL.createObjectURL(file);
    try {
      await image.decode();
    } catch {
      URL.revokeObjectURL(image.src);
      this.toasts.error('This picture could not be opened. Try a JPEG or PNG.');
      return;
    }
    this.clear();
    this.zoom.set(1);
    this.picture.set(image);
    this.place((FRAME - image.width * this.scale()) / 2, (FRAME - image.height * this.scale()) / 2);
  }
  clear(): void {
    const p = this.picture();
    if (p) URL.revokeObjectURL(p.src);
    this.picture.set(null);
    this.error.set('');
  }
  /** The picture always covers the frame. */
  private place(x: number, y: number): void {
    const p = this.picture();
    if (!p) return;
    this.x.set(Math.min(0, Math.max(FRAME - p.width * this.scale(), x)));
    this.y.set(Math.min(0, Math.max(FRAME - p.height * this.scale(), y)));
  }
  setZoom(zoom: number): void {
    const before = this.scale();
    this.zoom.set(Number(zoom));
    const by = this.scale() / before;
    const middle = FRAME / 2;
    this.place(middle - (middle - this.x()) * by, middle - (middle - this.y()) * by);
  }
  grab(e: PointerEvent): void {
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    this.held = { x: e.clientX - this.x(), y: e.clientY - this.y() };
  }
  drag(e: PointerEvent): void {
    if (this.held) this.place(e.clientX - this.held.x, e.clientY - this.held.y);
  }
  nudge(e: KeyboardEvent): void {
    const step = {
      ArrowLeft: [-8, 0],
      ArrowRight: [8, 0],
      ArrowUp: [0, -8],
      ArrowDown: [0, 8],
    }[e.key];
    if (!step) return;
    e.preventDefault();
    this.place(this.x() + step[0], this.y() + step[1]);
  }
  private readonly frame = viewChild<ElementRef<HTMLElement>>('frame');
  async save(): Promise<void> {
    const p = this.picture();
    if (!p || this.busy()) return;
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = OUTPUT;
    const s = this.scale();
    const side = FRAME / s;
    const ink = canvas.getContext('2d')!;
    // A JPEG has no transparency: fill it the way the preview shows it.
    ink.fillStyle = getComputedStyle(this.frame()!.nativeElement).backgroundColor;
    ink.fillRect(0, 0, OUTPUT, OUTPUT);
    ink.drawImage(p, -this.x() / s, -this.y() / s, side, side, 0, 0, OUTPUT, OUTPUT);
    this.busy.set(true);
    this.error.set('');
    try {
      const blob = await new Promise<Blob | null>((done) => canvas.toBlob(done, 'image/jpeg', 0.9));
      if (!blob) throw new Error('This picture could not be prepared. Try another one.');
      this.session.setUser(await this.api.request<GardenUser>('me/avatar', 'PUT', blob));
      this.clear();
      this.toasts.ok('Photo saved.');
    } catch (e) {
      this.error.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
}
