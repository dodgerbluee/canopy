import { Injectable, computed, inject, signal } from '@angular/core';
import { GardenConversation, type ChatPhoto } from './garden-conversation';

/** The plant a page is about, so a question need not name it. */
export interface ChatSubject {
  plantId: string;
  plantName: string;
  photo: ChatPhoto | null;
  photoProblem: string | null;
}

/** Opens the one assistant from anywhere. The shell renders it; pages only say
 * what they are about or hand over a question. */
@Injectable({ providedIn: 'root' })
export class GardenAssistant {
  private readonly chat = inject(GardenConversation);
  readonly open = signal(false);
  /** A modal over the page instead of a panel beside it. */
  readonly expanded = signal(false);
  readonly subject = signal<ChatSubject | null>(null);
  readonly thinking = computed(() => this.chat.asking());

  ask(question?: string): void {
    this.open.set(true);
    if (question) void this.chat.ask(question);
  }
  /** Leaving a page only takes back what that page said. */
  leave(plantId: string): void {
    if (this.subject()?.plantId === plantId) this.subject.set(null);
  }
}

/** Openers that fit the page the owner is on. */
export function promptsFor(section: string): string[] {
  switch (section) {
    case 'plants':
      return [
        'Which plant needs me most right now?',
        'How have my plants changed lately?',
        'Which plants are easiest to neglect?',
      ];
    case 'garden':
      return [
        'What does this week’s weather mean for my plants?',
        'Which soil will dry out first?',
        'Is anything at risk tonight?',
      ];
    case 'plan':
      return [
        'What should I do this month?',
        'What might ripen next?',
        'What could I plant next, and when?',
      ];
    default:
      return [
        'What needs me most this week?',
        'Which plants should I water, and why?',
        'What should I watch for this month?',
      ];
  }
}
