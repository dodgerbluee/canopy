import { ChangeDetectionStrategy, Component, input } from '@angular/core';

/** One setting: what it is and what it does on the left, its control on the
 * right. Project [badge] beside the title and [detail] for a richer second line. */
@Component({
  selector: 'ui-setting',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'setting-row' },
  template: `<ng-content select="[lead]" />
    <div class="setting-text">
      <strong>{{ title() }} <ng-content select="[badge]" /></strong>
      @if (detail()) {
        <p>{{ detail() }}</p>
      }
      <ng-content select="[detail]" />
    </div>
    <ng-content />`,
})
export class UiSetting {
  readonly title = input.required<string>();
  readonly detail = input('');
}
