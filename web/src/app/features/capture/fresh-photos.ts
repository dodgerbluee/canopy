import { Injectable, signal } from '@angular/core';

export interface FreshPhoto {
  plantId: string;
  photoId: string;
  at: number;
}

/** How long a new photo may wait for its check to be queued. The worker looks
 * every 20 seconds; some photos, such as old ones, are never checked. */
export const CHECK_WAIT_MS = 90_000;

/** Photos attached from any screen in this tab, so whichever page opens next
 * knows a check may be on its way. */
@Injectable({ providedIn: 'root' })
export class FreshPhotos {
  private readonly list = signal<readonly FreshPhoto[]>([]);
  readonly photos = this.list.asReadonly();

  note(plantId: string, photoId: string | null | undefined): void {
    if (photoId) this.list.update((l) => [...l, { plantId, photoId, at: Date.now() }]);
  }
  prune(): void {
    const from = Date.now() - CHECK_WAIT_MS;
    if (this.list().some((p) => p.at < from))
      this.list.update((l) => l.filter((p) => p.at >= from));
  }
}
