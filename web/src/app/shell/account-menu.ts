import { ChangeDetectionStrategy, Component, computed, inject, input } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { SessionService } from '../core/auth/session';
import { UiAvatar } from '../ui/avatar';
import { UiIcon } from '../ui/icon';
import { UiMenu, UiMenuItem } from '../ui/menu';
import { UiTheme } from '../ui/theme';

/** Whoever is signed in, and everything that is about them rather than the garden. */
@Component({
  selector: 'account-menu',
  imports: [RouterLink, UiAvatar, UiIcon, UiMenu, UiMenuItem],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<ui-menu
    [label]="'Account menu for ' + name()"
    [side]="side()"
    triggerClass="account-trigger"
  >
    <span uiMenuTrigger class="who">
      <ui-avatar [name]="name()" [src]="user()?.avatar ?? ''" [size]="32" />
      <span class="who-name">{{ name() }}</span>
      <ui-icon class="who-more" name="chevrons" [size]="16" />
    </span>
    <p class="menu-label" [class.is-shown-below]="side() === 'top'" role="presentation">
      {{ name() }}
    </p>
    <button type="button" uiMenuItem (triggered)="toggleTheme()">
      <ui-icon [name]="dark() ? 'sun' : 'moon'" [size]="18" />{{ dark() ? 'Light' : 'Dark' }} mode
    </button>
    <a uiMenuItem routerLink="/settings"><ui-icon name="settings" [size]="18" />Settings</a>
    @if (user()?.instanceAdmin) {
      <a uiMenuItem routerLink="/admin"><ui-icon name="shield" [size]="18" />Admin</a>
    }
    <div class="menu-line" role="separator"></div>
    <button type="button" uiMenuItem (triggered)="signOut()">
      <ui-icon name="sign-out" [size]="18" />Sign out
    </button>
    @if (version(); as v) {
      <div class="release" role="presentation">
        <a
          uiMenuItem
          href="https://github.com/dodgerbluee/canopy"
          target="_blank"
          rel="noopener noreferrer"
          aria-label="Canopy on GitHub"
          ><ui-icon class="github" name="github" [size]="16" [stroke]="2" />GitHub</a
        >
        <a
          uiMenuItem
          class="version"
          href="https://github.com/dodgerbluee/canopy/releases"
          target="_blank"
          rel="noopener noreferrer"
          [attr.aria-label]="'Version ' + v + ', release notes'"
          >{{ v }}<ui-icon name="tag" [size]="14" [stroke]="2"
        /></a>
      </div>
    }
  </ui-menu>`,
  styles: `
    :host,
    ui-menu {
      display: block;
    }
    .who {
      display: flex;
      align-items: center;
      gap: var(--sp-3);
      min-width: 0;
    }
    .who-name {
      flex: 1;
      min-width: 0;
      overflow: hidden;
      text-align: left;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .menu-label {
      margin: 0;
      color: var(--text-primary);
      font-size: var(--fs-small);
      font-weight: 700;
    }
    /* The full rail's button already says it. Elsewhere the button is only a picture. */
    @media (min-width: 1200px) {
      .is-shown-below {
        display: none;
      }
    }
    .menu-item:focus-visible {
      background: var(--surface-raised);
    }
    .release {
      display: flex;
    }
    /* As wide as the icons above, so the words line up. */
    .github {
      margin-inline: 1px;
    }
    .version {
      width: auto;
      gap: 6px;
      color: var(--text-muted);
      font-size: 13px;
    }
  `,
})
export class AccountMenu {
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly theme = inject(UiTheme);
  readonly side = input<'bottom' | 'top'>('top');
  protected readonly user = computed(() => this.session.info()?.user);
  protected readonly name = computed(() => this.user()?.username || 'Your account');
  protected readonly version = computed(() => this.session.info()?.version);
  protected readonly dark = computed(() => this.theme.theme() === 'dark');

  protected toggleTheme(): void {
    this.theme.set(this.dark() ? 'light' : 'dark');
  }
  protected async signOut(): Promise<void> {
    await this.session.logout();
    await this.router.navigateByUrl('/login');
  }
}
