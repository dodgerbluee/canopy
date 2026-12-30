import {
  Component,
  ElementRef,
  Injectable,
  effect,
  inject,
  signal,
  viewChild,
} from '@angular/core';

export interface Toast {
  id: number;
  message: string;
  kind: 'ok' | 'error';
}

/** Toasts never steal focus. Successes announce politely; errors assertively. */
@Injectable({ providedIn: 'root' })
export class UiToasts {
  private next = 1;
  private readonly timeout = 6000;
  readonly toasts = signal<Toast[]>([]);

  ok(message: string): void {
    // a retry that worked settles the earlier error
    this.toasts.update((ts) => ts.filter((t) => t.kind !== 'error'));
    this.push(message, 'ok');
  }
  error(message: string): void {
    this.push(message, 'error');
  }
  private push(message: string, kind: Toast['kind']): void {
    const t: Toast = { id: this.next++, message, kind };
    // the same words again replace the old message, not pile up on it
    this.toasts.update((ts) => [...ts.filter((o) => o.kind !== kind || o.message !== message), t]);
    setTimeout(() => this.dismiss(t.id), this.timeout);
  }
  dismiss(id: number): void {
    this.toasts.update((ts) => ts.filter((t) => t.id !== id));
  }
}

@Component({
  selector: 'ui-toast-region',
  template: `
    <div #layer class="toasts" popover="manual">
      <div class="toast-region" aria-live="polite" role="status" aria-label="Notifications">
        @for (t of polite(); track t.id) {
          <div class="toast">{{ t.message }}</div>
        }
      </div>
      <div class="toast-region" aria-live="assertive" role="alert" aria-label="Errors">
        @for (t of errors(); track t.id) {
          <div class="toast toast-error">{{ t.message }}</div>
        }
      </div>
    </div>
  `,
})
export class UiToastRegion {
  private readonly toasts = inject(UiToasts);
  private readonly layer = viewChild.required<ElementRef<HTMLElement>>('layer');

  constructor() {
    // Dialogs sit in the browser's top layer, where the last one shown wins:
    // show the toasts again for each new one, or an open dialog dims it.
    let last = -1;
    effect(() => {
      const newest = this.toasts.toasts().at(-1)?.id ?? 0;
      const el = this.layer().nativeElement;
      if (newest <= last || !el.isConnected || !el.showPopover) return;
      last = newest;
      if (el.matches(':popover-open')) el.hidePopover();
      el.showPopover();
    });
  }

  protected polite = () => this.toasts.toasts().filter((t) => t.kind === 'ok');
  protected errors = () => this.toasts.toasts().filter((t) => t.kind === 'error');
}
