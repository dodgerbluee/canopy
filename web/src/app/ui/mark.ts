import { Component, input } from '@angular/core';

/** The assistant's mark: an open palm holding Canopy's sprout. Canopy's own logo
 * is the plain sprout icon. Decorative — a name or text always sits beside it. It is drawn for a --nav-surface ground, which is
 * the same in both themes; the leaf veins are that ground showing through. */
@Component({
  selector: 'ui-mark',
  template: `
    <svg
      viewBox="10 24 175 175"
      [attr.width]="size()"
      [attr.height]="size()"
      aria-hidden="true"
      focusable="false"
    >
      <g class="sprout" [class.is-thinking]="thinking()">
        <g transform="translate(42.8 16.8) scale(5.1)">
          <path
            class="leaf"
            d="M12 15C4 16 3 6 3 6s10-1 9 9ZM12 12C12 3 21 3 21 3s1 9-9 9Z"
            stroke-width="1"
          />
          <path class="stem" d="M12 23V11.5" stroke-width="2.6" />
          <path class="vein" d="M10.6 13 7 9.3M13.6 10l3.6-3.5" stroke-width="1.1" />
        </g>
      </g>
      <path
        class="hand"
        d="M34 136H50C60 124 78 120 92 130Q98 134 106 134H122A10 10 0 0 1 122 154H132L160 134A10.5 10.5 0 0 1 173 150L138 180Q130 187 118 187H34ZM122 154H92"
        stroke-width="8"
      />
      <rect class="cuff" x="14" y="128" width="22" height="66" rx="6" />
    </svg>
  `,
  styles: `
    :host {
      display: inline-flex;
      flex: none;
    }
    svg {
      display: block;
      fill: none;
      stroke-linecap: round;
      stroke-linejoin: round;
    }
    /* the sprout sways from where it meets the palm */
    .sprout {
      transform-box: view-box;
      transform-origin: 94px 110px;
    }
    .is-thinking {
      animation: sway 1.6s ease-in-out infinite alternate;
    }
    @keyframes sway {
      from {
        transform: rotate(-9deg);
      }
      to {
        transform: rotate(9deg);
      }
    }
    .leaf {
      fill: var(--mark-leaf);
      stroke: var(--mark-leaf);
    }
    .stem {
      stroke: var(--mark-leaf);
      stroke-linecap: butt;
    }
    .vein {
      stroke: var(--nav-surface);
    }
    .hand {
      stroke: var(--nav-brand);
    }
    .cuff {
      fill: var(--nav-brand);
    }
  `,
})
export class UiMark {
  /** rendered box in px */
  readonly size = input(32);
  /** the assistant is working on something */
  readonly thinking = input(false);
}
