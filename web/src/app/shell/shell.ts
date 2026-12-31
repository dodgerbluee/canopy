import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router, RouterLink, RouterOutlet } from '@angular/router';
import { filter } from 'rxjs';
import { SessionService } from '../core/auth/session';
import { GardenAssistant, promptsFor } from '../features/assistant/garden-assistant';
import { GardenChatDialog } from '../features/assistant/garden-chat';
import { UiIcon, type UiIconName } from '../ui/icon';
import { UiMark } from '../ui/mark';
import { UiTheme } from '../ui/theme';
import { UiToastRegion } from '../ui/toast';
import { AccountMenu } from './account-menu';

type Section = 'today' | 'plants' | 'rounds' | 'garden' | 'plan' | 'more' | 'settings';
interface NavItem {
  path: string;
  label: string;
  icon: UiIconName;
  section: Section;
}

/** The places every size of screen names. A phone and the narrow rail stop here. */
const NAV: NavItem[] = [
  { path: '/', label: 'Today', icon: 'check', section: 'today' },
  { path: '/plants', label: 'Plants', icon: 'leaf', section: 'plants' },
  { path: '/rounds', label: 'Rounds', icon: 'camera', section: 'rounds' },
  { path: '/watch', label: 'Garden', icon: 'sun', section: 'garden' },
  { path: '/year', label: 'Plan', icon: 'calendar', section: 'plan' },
];
/** A wide screen has room to name every page, grouped by what it is for. */
const GROUPS: { label: string; items: Omit<NavItem, 'section'>[] }[] = [
  {
    label: 'Your garden now',
    items: [
      { path: '/', label: 'Today', icon: 'check' },
      { path: '/plants', label: 'Plants', icon: 'leaf' },
      { path: '/watch', label: 'Garden', icon: 'sun' },
      { path: '/rounds', label: 'Rounds', icon: 'camera' },
    ],
  },
  {
    label: 'Plan ahead',
    items: [
      { path: '/year', label: 'This season', icon: 'sprout' },
      { path: '/care', label: 'Scheduled care', icon: 'clock' },
      { path: '/planning', label: 'New plantings', icon: 'flower' },
      { path: '/calendar', label: 'Calendar', icon: 'calendar' },
    ],
  },
  {
    label: 'Look back',
    items: [
      { path: '/journal', label: 'Journal', icon: 'book' },
      { path: '/insights', label: 'AI reviews', icon: 'sparkles' },
      { path: '/purchases', label: 'Purchases', icon: 'receipt' },
      { path: '/inbox', label: 'Inbox', icon: 'inbox' },
    ],
  },
];

/** The place an address belongs to, for the menu and the assistant's openers. */
export function sectionFor(url: string): Section {
  switch (url.split(/[?#]/)[0].split('/')[1] ?? '') {
    case '':
      return 'today';
    case 'plants':
      return 'plants';
    case 'rounds':
      return 'rounds';
    case 'watch':
      return 'garden';
    case 'year':
    case 'planning':
    case 'calendar':
    case 'care':
      return 'plan';
    case 'settings':
    case 'admin':
      return 'settings';
    default:
      return 'more';
  }
}

/**
 * Official UI01 shell: forest sidebar + warm canvas over the guarded routes,
 * each page naming itself. A wide rail names every page in three groups; the
 * narrow rail and phones show the five main places and a menu for the rest. The assistant belongs to
 * the shell, so it is one tap away on every page and keeps its conversation.
 */
@Component({
  selector: 'app-shell',
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './shell.html',
  styleUrl: './shell.css',
  imports: [AccountMenu, RouterOutlet, RouterLink, GardenChatDialog, UiIcon, UiMark, UiToastRegion],
})
export class AppShell {
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);

  private path = this.router.url.split(/[?#]/)[0];
  protected readonly assistant = inject(GardenAssistant);
  protected readonly nav = NAV;
  protected readonly groups = GROUPS;
  protected readonly url = signal(this.path);
  protected readonly section = signal(sectionFor(this.router.url));
  protected readonly openers = computed(() => promptsFor(this.section()));

  constructor() {
    inject(UiTheme);
    this.router.events
      .pipe(
        filter((ev): ev is NavigationEnd => ev instanceof NavigationEnd),
        takeUntilDestroyed(),
      )
      .subscribe((ev) => {
        this.section.set(sectionFor(ev.urlAfterRedirects));
        // A new page starts at its top; tab and filter changes keep their place.
        const path = ev.urlAfterRedirects.split(/[?#]/)[0];
        if (path !== this.path && !ev.urlAfterRedirects.includes('#')) window.scrollTo(0, 0);
        this.path = path;
        this.url.set(path);
      });

    // A 401 from any GraphQL call (session.markExpired) flips state to 'anon'
    // with ended 'expired', but nothing navigates: a busy/dirty modal route
    // would just sit there. Mirror authGuard's target here so the shell leaves
    // the guarded area; the entry guard already lets signed-out visitors
    // through, so the modal disposes without a prompt. Initial unknown/anon
    // and normal logout (ended 'logout', which navigates itself) are ignored.
    effect(() => {
      if (this.session.state() === 'anon' && this.session.ended() === 'expired') {
        void this.router.navigate(['/login'], {
          queryParams: { returnUrl: this.router.url },
          fragment: 'expired',
        });
      }
    });
  }

  protected isAt(path: string): boolean {
    return path === '/' ? this.url() === '/' : (this.url() + '/').startsWith(path + '/');
  }

  protected skip(ev: Event): void {
    // <base href="/"> would turn a bare #main link into a trip home.
    ev.preventDefault();
    document.getElementById('main')?.focus();
  }
}
