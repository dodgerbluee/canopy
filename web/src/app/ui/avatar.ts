import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

const HUES = ['fern', 'teal', 'sky', 'plum', 'berry', 'clay'];

/** Someone's photo, or their first letter on a color that stays theirs. */
@Component({
  selector: 'ui-avatar',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `@if (src()) {
    <img [src]="src()" alt="" />
  }`,
  host: {
    'aria-hidden': 'true',
    '[attr.data-letter]': 'src() ? null : letter()',
    '[style.width.px]': 'size()',
    '[style.height.px]': 'size()',
    '[style.font-size.px]': 'size() * 0.42',
    '[style.background]': 'hue()',
  },
  styles: `
    :host {
      display: inline-grid;
      place-items: center;
      flex: none;
      overflow: hidden;
      border-radius: 50%;
      color: var(--avatar-fg);
      font-weight: 700;
      line-height: 1;
    }
    /* Drawn, not written: the name beside it is what a screen reader needs. */
    :host([data-letter])::before {
      content: attr(data-letter);
    }
    img {
      display: block;
      width: 100%;
      height: 100%;
      object-fit: cover;
    }
  `,
})
export class UiAvatar {
  readonly name = input.required<string>();
  readonly src = input('');
  readonly size = input(36);
  protected readonly letter = computed(() => ([...this.name().trim()][0] ?? '?').toUpperCase());
  protected readonly hue = computed(() => {
    const sum = [...this.name()].reduce((n, c) => n + c.charCodeAt(0), 0);
    return `var(--avatar-${HUES[sum % HUES.length]})`;
  });
}
