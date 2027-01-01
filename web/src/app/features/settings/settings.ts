import { ChangeDetectionStrategy, Component, computed, effect, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { SessionService } from '../../core/auth/session';
import { UiNavTabs } from '../../ui/nav-tabs';
import { UiTheme } from '../../ui/theme';
import { AccountSettings } from './account';
import { AgentConnections } from './agents/agents';
import { AiStatusPanel } from './ai-status';
import { GardenDetails } from './garden-details';
import { PeopleSettings } from './people';
import { IntegrationSettings } from './integration-settings';
import { SensorSettings } from './sensor-settings';
import { WatchSettings } from './watch-settings';
import { YourData } from './your-data';

const TABS = [
  { id: 'garden', path: '/settings/garden', label: 'Garden', admin: false },
  { id: 'watch', path: '/settings/watch', label: 'Garden watch', admin: true },
  { id: 'people', path: '/settings/people', label: 'People', admin: false },
  { id: 'integrations', path: '/settings/integrations', label: 'Integrations', admin: true },
  { id: 'appearance', path: '/settings/appearance', label: 'Appearance', admin: false },
  { id: 'account', path: '/settings/account', label: 'Account', admin: false },
  { id: 'data', path: '/settings/data', label: 'Your data', admin: false },
];
const THEMES = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'System' },
] as const;

/** The garden's settings and your own. What belongs to the whole installation
 * lives in Admin, which is built from the same parts. */
@Component({
  selector: 'settings-page',
  imports: [
    AccountSettings,
    AgentConnections,
    AiStatusPanel,
    GardenDetails,
    PeopleSettings,
    IntegrationSettings,
    SensorSettings,
    UiNavTabs,
    WatchSettings,
    YourData,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './settings.html',
})
export class SettingsPage {
  protected readonly theme = inject(UiTheme);
  protected readonly themes = THEMES;
  private readonly session = inject(SessionService);
  /** From the address: /settings/:tab */
  private readonly params = toSignal(inject(ActivatedRoute).paramMap);
  protected readonly tabs = computed(() => {
    const admin = this.session.info()?.user?.role === 'ADMIN';
    return TABS.filter((t) => admin || !t.admin);
  });
  protected readonly current = computed(
    () => (this.tabs().find((t) => t.id === this.params()?.get('tab')) ?? this.tabs()[0]).id,
  );

  constructor() {
    /* An address for a tab this person does not have leads to one they do. */
    const router = inject(Router);
    effect(() => {
      const asked = this.params()?.get('tab');
      if (asked && asked !== this.current())
        void router.navigateByUrl('/settings/' + this.current(), { replaceUrl: true });
    });
  }
}
