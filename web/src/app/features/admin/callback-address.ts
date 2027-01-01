import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  inject,
  input,
  signal,
} from '@angular/core';
import { UiIcon } from '../../ui/icon';

/** Where the provider sends people back to, whole, with a button to copy it. */
@Component({
  selector: 'admin-callback-address',
  imports: [UiIcon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <span class="label">Callback address</span>
    <code>{{ address() }}</code>
    <!-- The form opens here, at its top: its first field may be far down on a phone. -->
    <button
      type="button"
      class="btn btn-primary"
      cdkFocusInitial
      aria-label="Copy callback address"
      (click)="copy()"
    >
      <ui-icon [name]="result() === 'copied' ? 'check' : 'copy'" [size]="16" />
      {{ result() === 'copied' ? 'Copied' : 'Copy' }}
    </button>
    <span role="status" [class]="result() === 'failed' ? 'field-error' : 'visually-only'">
      @switch (result()) {
        @case ('copied') {
          Callback address copied
        }
        @case ('failed') {
          Could not copy. Select the address and copy it yourself.
        }
      }
    </span>
  `,
  styles: `
    :host {
      position: relative;
      display: grid;
      gap: var(--sp-2);
      min-width: 0;
    }
    .label {
      font-size: var(--fs-small);
      font-weight: 600;
    }
    code {
      padding: var(--sp-2) var(--sp-3);
      border: 1px solid var(--border-decorative);
      border-radius: var(--radius-field);
      background: var(--surface-base);
      font-family: var(--font-mono);
      font-size: var(--fs-small);
      line-height: var(--lh-body);
      overflow-wrap: anywhere;
      user-select: all;
    }
    .field-error {
      margin: 0;
    }
  `,
})
export class CallbackAddress {
  readonly address = input.required<string>();
  protected readonly result = signal<'copied' | 'failed' | null>(null);
  private timer?: ReturnType<typeof setTimeout>;

  constructor() {
    inject(DestroyRef).onDestroy(() => clearTimeout(this.timer));
  }

  protected async copy(): Promise<void> {
    clearTimeout(this.timer);
    try {
      await navigator.clipboard.writeText(this.address());
      this.result.set('copied');
      this.timer = setTimeout(() => this.result.set(null), 2000);
    } catch {
      // Plain HTTP has no clipboard access.
      this.result.set('failed');
    }
  }
}
