import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';
import { UiPhoto } from '../../ui/photo';
import { GardenTimePipe } from './garden-time';
import { VERDICT, type PhotoCheck } from './watch-data';

/** One AI photo check, in plain language. Observations and guesses stay apart. */
@Component({
  selector: 'photo-finding',
  imports: [GardenTimePipe, RouterLink, UiPhoto],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './watch.css',
  template: `@let c = check();
    <article class="card finding">
      <ui-photo
        [src]="'/api/media/' + c.assetId + '/medium'"
        [alt]="'Photo of ' + c.plantName"
        [expandable]="true"
        [originalSrc]="'/api/media/' + c.assetId + '/original'"
        framing="auto"
      />
      <div class="finding-meta">
        @if (showPlant()) {
          <a [routerLink]="['/plants', c.plantId]">{{ c.plantName }}</a>
        }
        <span class="caption"> {{ c.createdAt | gardenTime: timezone() : 'day' }}</span>
        @if (c.verdict) {
          <span class="tone-label" [attr.data-tone]="verdicts[c.verdict].tone">{{
            verdicts[c.verdict].label
          }}</span>
        }
      </div>
      @switch (c.state) {
        @case ('READY') {
          <h3>{{ c.headline }}</h3>
          @if (c.nextStep) {
            <p><strong>Next:</strong> {{ c.nextStep }}</p>
          }
          <details class="evidence">
            <summary>What the AI saw</summary>
            @if (c.observations.length) {
              <p>In the photo</p>
              <ul>
                @for (o of c.observations; track $index) {
                  <li>{{ o }}</li>
                }
              </ul>
            }
            @if (c.changes.length) {
              <p>Since the earlier photo</p>
              <ul>
                @for (o of c.changes; track $index) {
                  <li>{{ o }}</li>
                }
              </ul>
            }
            @if (c.lookouts.length) {
              <p>Possible reasons, not a diagnosis</p>
              <ul>
                @for (l of c.lookouts; track $index) {
                  <li>{{ l.text }} ({{ l.confidence.toLowerCase() }} confidence)</li>
                }
              </ul>
            }
          </details>
        }
        @case ('FAILED') {
          <p>{{ c.error }}</p>
        }
        @default {
          <p role="status">Checking this photo…</p>
        }
      }
      <div class="row">
        @if (c.state === 'READY' && !c.dismissed && c.verdict !== 'HEALTHY') {
          <button type="button" class="btn" (click)="dismissed.emit(c.id)">Mark as handled</button>
        }
        @if (c.state === 'READY' || c.state === 'FAILED') {
          <button type="button" class="btn btn-ghost" (click)="recheck.emit(c.photoId)">
            Check again
          </button>
        }
      </div>
    </article>`,
})
export class PhotoFinding {
  readonly check = input.required<PhotoCheck>();
  readonly timezone = input<string | null>(null);
  readonly showPlant = input(true);
  readonly dismissed = output<string>();
  readonly recheck = output<string>();
  protected readonly verdicts = VERDICT;
}
