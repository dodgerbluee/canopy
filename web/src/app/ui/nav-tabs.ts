import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  effect,
  inject,
  input,
} from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router, RouterLink, RouterLinkActive } from '@angular/router';
import { filter } from 'rxjs';

/** Tabs that are pages, each with its own address. */
@Component({
  selector: 'ui-nav-tabs',
  imports: [RouterLink, RouterLinkActive],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<nav class="tabs" [attr.aria-label]="label()">
    @for (t of tabs(); track t.path) {
      <a [routerLink]="t.path" routerLinkActive ariaCurrentWhenActive="page">{{ t.label }}</a>
    }
  </nav>`,
})
export class UiNavTabs {
  readonly label = input.required<string>();
  readonly tabs = input.required<readonly { path: string; label: string }[]>();
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly moved = toSignal(
    inject(Router).events.pipe(filter((e) => e instanceof NavigationEnd)),
  );

  constructor() {
    /* The row scrolls sideways on a phone: keep the open tab in sight. */
    effect(() => {
      this.moved();
      this.tabs();
      setTimeout(() => {
        const nav = this.host.firstElementChild;
        const tab = nav?.querySelector<HTMLElement>('[aria-current]');
        if (nav && tab) nav.scrollLeft = tab.offsetLeft - (nav.clientWidth - tab.offsetWidth) / 2;
      });
    });
  }
}
