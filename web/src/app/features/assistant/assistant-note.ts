import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';
import { UiMark } from '../../ui/mark';
import { GardenAssistant } from './garden-assistant';

/** Two prompts at most: the chat itself offers the rest.
 * What Canopy makes of this page, in a sentence or two, with a way to ask on. */
@Component({
  selector: 'assistant-note',
  imports: [UiMark],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section aria-label="From your assistant">
    <ui-mark [size]="60" [thinking]="busy() || assistant.thinking()" />
    <div>
      <ng-content />
      @if (prompts().length) {
        <div class="prompts">
          @for (p of prompts().slice(0, 2); track p) {
            <button type="button" (click)="assistant.ask(p)">{{ p }}</button>
          }
        </div>
      }
    </div>
  </section>`,
  styles: `
    :host {
      display: block;
      margin-bottom: var(--sp-6);
    }
    section {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr);
      gap: var(--sp-6);
      align-items: center;
      padding: var(--sp-6);
      border-radius: var(--radius-hero);
      background: var(--nav-surface);
      color: var(--nav-fg);
    }
    .prompts {
      display: flex;
      flex-wrap: wrap;
      gap: var(--sp-2);
      margin-top: var(--sp-4);
    }
    .prompts button {
      min-height: var(--touch-min);
      padding: var(--sp-2) var(--sp-4);
      border: 1px solid var(--nav-hairline);
      border-radius: var(--radius-pill);
      color: var(--nav-brand);
      font-size: var(--fs-small);
      line-height: var(--lh-small);
      font-weight: 600;
      text-align: left;
    }
    .prompts button:hover {
      border-color: var(--nav-accent);
      background: var(--nav-hover);
    }
    .prompts button:focus-visible {
      outline-color: var(--nav-accent);
    }
    :host ::ng-deep section > div > :is(h2, p) {
      margin: 0;
      max-width: 62ch;
    }
    :host ::ng-deep section h2 {
      font-family: var(--font-editorial);
      font-size: var(--fs-h2);
      line-height: 1.2;
      font-weight: 400;
      color: var(--nav-brand);
    }
    :host ::ng-deep section h2 + p {
      margin-top: var(--sp-2);
    }
    :host ::ng-deep section a {
      color: var(--nav-accent);
    }
    @media (max-width: 767px) {
      section {
        gap: var(--sp-4);
        padding: var(--sp-4);
        align-items: start;
      }
      ui-mark {
        zoom: 0.72;
      }
      :host ::ng-deep section h2 {
        font-size: var(--fs-h2);
      }
    }
  `,
})
export class AssistantNote {
  readonly prompts = input<string[]>([]);
  readonly busy = input(false);
  protected readonly assistant = inject(GardenAssistant);
}
