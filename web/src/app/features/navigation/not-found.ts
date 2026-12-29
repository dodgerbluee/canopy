import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink } from '@angular/router';

/** Any address the app does not know, shown inside the shell so the menu stays. */
@Component({
  selector: 'not-found-page',
  imports: [RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="card" aria-labelledby="nf-h">
    <h1 id="nf-h">Page not found</h1>
    <p>Nothing grows at this address. The link may be old, or mistyped.</p>
    <div class="row wrap">
      <a class="btn btn-primary" routerLink="/">Go to Today</a>
      <a class="btn" routerLink="/plants">See your plants</a>
    </div>
  </section>`,
  styles: `
    section {
      max-width: 560px;
    }
  `,
})
export class NotFoundPage {}
