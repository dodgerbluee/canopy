import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { UiEntryDialog } from './entry-dialog';

/** The one "are you sure" for anything that ends or deletes something. */
@Component({
  selector: 'ui-confirm',
  imports: [UiEntryDialog],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<ui-entry-dialog
    [open]="open()"
    [title]="title()"
    [description]="description()"
    size="compact"
    [busy]="busy()"
    [dirty]="false"
    (dismissed)="dismissed.emit()"
  >
    <ng-content />
    @if (error()) {
      <p class="field-error" role="alert">{{ error() }}</p>
    }
    <div class="form-actions">
      <button type="button" class="btn" [disabled]="busy()" (click)="dismissed.emit()">
        {{ cancel() }}
      </button>
      <button
        type="button"
        class="btn"
        [class.btn-danger]="danger()"
        [class.btn-primary]="!danger()"
        [disabled]="busy()"
        (click)="confirmed.emit()"
      >
        {{ busy() ? 'Working…' : action() }}
      </button>
    </div>
  </ui-entry-dialog>`,
})
export class UiConfirm {
  readonly open = input(false);
  readonly title = input.required<string>();
  readonly description = input('');
  readonly action = input.required<string>();
  readonly cancel = input('Cancel');
  readonly danger = input(true);
  readonly busy = input(false);
  readonly error = input('');
  readonly confirmed = output<void>();
  readonly dismissed = output<void>();
}
