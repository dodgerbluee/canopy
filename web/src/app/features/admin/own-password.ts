import { ChangeDetectionStrategy, Component, input, model } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { askForPassword, type GardenUser } from '../../core/auth/accounts';
import { UiReveal } from '../../ui/reveal';

/** What stops an admin from confirming with this password, or ''. The server
 * checks it; this only saves a request that cannot work. */
export function ownPasswordProblem(me: GardenUser | undefined, password: string): string {
  if (me && !me.hasPassword) return 'This takes a password of your own. ' + askForPassword(me);
  return password ? '' : 'Enter your own current password.';
}

/** Asks the acting admin to confirm with their own password, inside the form
 * of the change that needs it. */
@Component({
  selector: 'admin-own-password',
  imports: [FormsModule, UiReveal],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (me()?.hasPassword) {
      <label for="own-password"
        >Your current password<input
          id="own-password"
          class="input"
          type="password"
          name="currentPassword"
          autocomplete="current-password"
          required
          [(ngModel)]="password"
          [ngModelOptions]="{ standalone: true }"
          [disabled]="busy()"
      /></label>
      <p class="field-hint">Needed to {{ purpose() }}</p>
    } @else if (me(); as admin) {
      <p class="field-hint">
        You need your own password to {{ purpose() }}, and you have none. {{ advice(admin) }}
      </p>
    }
  `,
  styles: `
    :host {
      display: grid;
      gap: var(--sp-2);
      min-width: 0;
    }
    :host .field-hint {
      margin: 0;
    }
  `,
})
export class OwnPassword {
  readonly me = input<GardenUser>();
  readonly busy = input(false);
  /** What it is for, such as "add a provider". */
  readonly purpose = input.required<string>();
  readonly password = model.required<string>();
  protected readonly advice = askForPassword;
}
