import { ChangeDetectionStrategy, Component } from '@angular/core';
import { UiNavTabs } from '../../ui/nav-tabs';

/** The four views of what is ahead, shared by each of their pages. */
@Component({
  selector: 'plan-nav',
  imports: [UiNavTabs],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<ui-nav-tabs label="Plan" [tabs]="views" />`,
  styles: `
    /* A wide screen lists these pages in the menu already. */
    @media (min-width: 1200px) {
      :host {
        display: none;
      }
    }
  `,
})
export class PlanNav {
  protected readonly views = [
    { path: '/year', label: 'This season' },
    { path: '/care', label: 'Scheduled care' },
    { path: '/planning', label: 'New plantings' },
    { path: '/calendar', label: 'Calendar' },
  ];
}
