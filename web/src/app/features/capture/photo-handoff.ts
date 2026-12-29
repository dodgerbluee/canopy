import { Injectable } from '@angular/core';

/**
 * Photos chosen before their plant existed. The add-plant form leaves them
 * here and the new plant's upload queue collects them once, so progress,
 * failures and retries stay in the one place that already handles them.
 */
@Injectable({ providedIn: 'root' })
export class PhotoHandoff {
  private held: { plantId: string; files: File[] } | null = null;

  give(plantId: string, files: File[]): void {
    this.held = { plantId, files };
  }
  waiting(plantId: string): boolean {
    return this.held?.plantId === plantId;
  }
  take(plantId: string | null): File[] {
    if (!plantId || this.held?.plantId !== plantId) return [];
    const { files } = this.held;
    this.held = null;
    return files;
  }
}
