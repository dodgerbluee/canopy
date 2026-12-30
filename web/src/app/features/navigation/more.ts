import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { RouterLink } from '@angular/router';
import { SessionService } from '../../core/auth/session';
import { UiIcon, type UiIconName } from '../../ui/icon';

@Component({
  selector: 'garden-more',
  imports: [RouterLink, UiIcon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<header class="page-head">
      <div>
        <h1>Everything in Canopy</h1>
        <p class="purpose">Every page, by what it is for.</p>
      </div>
    </header>
    @for (group of shown(); track group.label) {
      <section [attr.aria-labelledby]="'more-' + $index">
        <h2 [id]="'more-' + $index">{{ group.label }}</h2>
        <nav class="more-grid" [attr.aria-label]="group.label">
          @for (item of group.items; track item.path) {
            <a class="card more-link" [routerLink]="item.path"
              ><span class="more-icon"><ui-icon [name]="item.icon" [size]="24" /></span
              ><span
                ><strong>{{ item.label }}</strong
                ><small>{{ item.description }}</small></span
              ><ui-icon name="arrow-up-right" [size]="17"
            /></a>
          }
        </nav>
      </section>
    }`,
  styles: `
    :host {
      display: block;
    }
    section {
      margin-top: var(--sp-6);
    }
    .more-grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
      gap: 14px;
    }
    .more-link {
      display: flex;
      align-items: center;
      gap: 16px;
      text-decoration: none;
      color: var(--text-primary);
      padding: 22px;
      min-width: 0;
    }
    .more-link > span:nth-child(2) {
      flex: 1;
      min-width: 0;
    }
    .more-icon {
      color: var(--accent);
      background: var(--surface-raised);
      padding: 12px;
      border-radius: var(--radius-card);
    }
    .more-link strong {
      display: block;
      font-size: var(--fs-small);
    }
    .more-link small {
      display: block;
      color: var(--text-muted);
      line-height: 1.6;
      margin-top: 5px;
    }
    .more-link:hover {
      border-color: var(--accent);
    }
    @media (max-width: 600px) {
      .more-link {
        padding: 18px;
      }
    }
  `,
})
export class MorePage {
  private readonly session = inject(SessionService);
  protected readonly shown = computed(() => {
    const admin = !!this.session.info()?.user?.instanceAdmin;
    return this.groups.map((g) => ({
      ...g,
      items: g.items.filter((i) => admin || i.path !== '/admin'),
    }));
  });
  readonly groups: {
    label: string;
    items: { path: string; label: string; description: string; icon: UiIconName }[];
  }[] = [
    {
      label: 'Plan ahead',
      items: [
        {
          path: '/year',
          label: 'This season',
          description: 'When to prune, feed and harvest each plant.',
          icon: 'sprout',
        },
        {
          path: '/care',
          label: 'Scheduled care',
          description: 'Checks and jobs from your care plans, by date.',
          icon: 'clock',
        },
        {
          path: '/planning',
          label: 'New plantings',
          description: 'Ideas for what to grow, and when to start.',
          icon: 'flower',
        },
        {
          path: '/calendar',
          label: 'Calendar',
          description: 'Watering, rain and photos on the day they happened.',
          icon: 'calendar',
        },
      ],
    },
    {
      label: 'Look back',
      items: [
        {
          path: '/journal',
          label: 'Journal',
          description: 'Everything that happened, plant by plant.',
          icon: 'book',
        },
        {
          path: '/rounds',
          label: 'Photo round',
          description: 'Photograph every plant in one walk.',
          icon: 'camera',
        },
        {
          path: '/insights',
          label: 'AI reviews',
          description: 'Suggestions to accept and photo comparisons.',
          icon: 'sparkles',
        },
        {
          path: '/purchases',
          label: 'Purchases',
          description: 'Receipts and what your garden cost.',
          icon: 'receipt',
        },
        {
          path: '/inbox',
          label: 'Inbox',
          description: 'Reminders Canopy has sent you.',
          icon: 'inbox',
        },
      ],
    },
    {
      label: 'Set up',
      items: [
        {
          path: '/settings',
          label: 'Settings',
          description: 'Your garden, its people, AI, sensors and your account.',
          icon: 'settings',
        },
        {
          path: '/admin',
          label: 'Admin',
          description: 'Every account, single sign-on and server logs.',
          icon: 'shield',
        },
      ],
    },
  ];
}
