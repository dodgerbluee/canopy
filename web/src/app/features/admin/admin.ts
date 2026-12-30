import { ChangeDetectionStrategy, Component, computed, effect, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { UiNavTabs } from '../../ui/nav-tabs';
import { AdminLogs } from './logs';
import { AdminSignIn } from './sign-in';
import { AdminUsers } from './users';

const TABS = [
  { id: 'users', path: '/admin/users', label: 'Users' },
  { id: 'sign-in', path: '/admin/sign-in', label: 'Sign-in' },
  { id: 'logs', path: '/admin/logs', label: 'Logs' },
];

/** What belongs to the whole installation, for instance admins only. */
@Component({
  selector: 'admin-page',
  imports: [AdminLogs, AdminSignIn, AdminUsers, UiNavTabs],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<header class="page-head">
      <div>
        <h1>Admin</h1>
        <p class="purpose">Accounts, sign-in and server logs for this Canopy.</p>
      </div>
    </header>
    <ui-nav-tabs label="Admin sections" [tabs]="tabs" />
    <div class="settings">
      @switch (current()) {
        @case ('users') {
          <admin-users />
        }
        @case ('sign-in') {
          <admin-sign-in />
        }
        @case ('logs') {
          <admin-logs />
        }
      }
    </div>`,
})
export class AdminPage {
  protected readonly tabs = TABS;
  /** From the address: /admin/:tab */
  private readonly params = toSignal(inject(ActivatedRoute).paramMap);
  protected readonly current = computed(
    () => (TABS.find((t) => t.id === this.params()?.get('tab')) ?? TABS[0]).id,
  );

  constructor() {
    const router = inject(Router);
    effect(() => {
      const asked = this.params()?.get('tab');
      if (asked && asked !== this.current())
        void router.navigateByUrl('/admin/' + this.current(), { replaceUrl: true });
    });
  }
}
