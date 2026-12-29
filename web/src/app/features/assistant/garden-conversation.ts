import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { ChatGardenDocument, type ChatGardenMutation } from '@canopy/contracts';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient } from '../../core/graphql/client';
import { resultData } from '../calendar/calendar-data';

export type ChatAnswer = ChatGardenMutation['chatGarden'];
/** One photo already in the garden that a question can be about. */
export interface ChatPhoto {
  id: string;
  assetId: string;
  plantName: string;
}
export interface ChatTurn {
  question: string;
  photo: ChatPhoto | null;
  answer: ChatAnswer;
}

/** The one conversation about this garden, shared by every page. It lives in
 * memory, outlasts the dialog so a slow model can finish, and ends on sign-out. */
@Injectable({ providedIn: 'root' })
export class GardenConversation {
  private readonly gql = inject(GraphQLClient);
  private readonly session = inject(SessionService);
  private request?: AbortController;
  private timer?: ReturnType<typeof setInterval>;
  readonly question = signal('');
  readonly pending = signal('');
  readonly pendingPhoto = signal<ChatPhoto | null>(null);
  readonly asking = signal(false);
  /** Whole seconds since the current question was sent. */
  readonly waited = signal(0);
  readonly error = signal('');
  readonly needsModel = signal(false);
  readonly turns = signal<ChatTurn[]>([]);
  readonly answer = computed(() => this.turns().at(-1)?.answer ?? null);

  constructor() {
    effect(() => {
      if (this.session.state() === 'anon') untracked(() => this.reset());
    });
  }
  reset(): void {
    this.cancel();
    this.turns.set([]);
    this.question.set('');
    this.error.set('');
    this.needsModel.set(false);
  }
  cancel(): void {
    this.request?.abort();
    if (this.asking()) this.question.set(this.pending());
    this.stop();
  }
  private stop(): void {
    clearInterval(this.timer);
    this.asking.set(false);
    this.pendingPhoto.set(null);
  }
  async ask(text: string, photo: ChatPhoto | null = null): Promise<void> {
    if (this.asking()) return;
    const question = text.trim();
    if (question.length < 3) {
      this.error.set('Enter a question first.');
      return;
    }
    this.asking.set(true);
    this.pending.set(question);
    this.pendingPhoto.set(photo);
    this.error.set('');
    this.needsModel.set(false);
    this.request?.abort();
    const request = (this.request = new AbortController());
    const current = () => this.request === request && !request.signal.aborted;
    const start = Date.now();
    this.waited.set(0);
    clearInterval(this.timer);
    this.timer = setInterval(() => this.waited.set(Math.round((Date.now() - start) / 1000)), 1000);
    try {
      const history = this.turns()
        .slice(-6)
        .flatMap((t) => [
          {
            mine: true,
            text: t.photo ? `${t.question} (with a photo of ${t.photo.plantName})` : t.question,
          },
          { mine: false, text: t.answer.answer ?? '' },
        ]);
      const answer = resultData(
        await this.gql.mutate(
          ChatGardenDocument,
          { question, history, ...(photo ? { photoId: photo.id } : {}) },
          request.signal,
        ),
      ).chatGarden;
      if (!current()) return;
      if (answer.problems.length) {
        this.needsModel.set(answer.problems.some((p) => p.code === 'CAPABILITY_UNAVAILABLE'));
        throw new Error(answer.problems.map((p) => p.message).join(' '));
      }
      if (!answer.answer) throw new Error('The model gave no answer. Try asking another way.');
      this.turns.update((t) => [...t, { question, photo, answer }]);
      this.question.set('');
    } catch (e) {
      if (!current()) return;
      // The question comes back so it can be sent again or reworded.
      this.question.set(question);
      this.error.set(e instanceof Error ? e.message : 'Garden chat is unavailable.');
    } finally {
      if (this.request === request) this.stop();
    }
  }
}
