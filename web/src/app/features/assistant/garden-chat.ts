import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  Injector,
  computed,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { UiPhoto } from '../../ui/photo';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { GardenConversation, type ChatPhoto } from './garden-conversation';

/** The window onto the garden's one conversation. */
@Component({
  selector: 'garden-chat-dialog',
  imports: [FormsModule, NgTemplateOutlet, RouterLink, UiEntryDialog, UiPhoto],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './garden-chat.html',
  styleUrls: ['../seasons/seasons-dialogs.css'],
})
export class GardenChatDialog {
  readonly open = input(false);
  readonly dismissed = output<void>();
  /** The plant this page is about, so a question need not name it. */
  readonly about = input('');
  /** A photo the question may be about, and why it cannot be used right now. */
  readonly photo = input<ChatPhoto | null>(null);
  readonly photoProblem = input<string | null>(null);
  private readonly chat = inject(GardenConversation);
  private readonly injector = inject(Injector);
  readonly chatDialog = viewChild<UiEntryDialog>('chatDialog');
  private alive = true;
  readonly question = this.chat.question;
  readonly pending = this.chat.pending;
  readonly pendingPhoto = this.chat.pendingPhoto;
  readonly asking = this.chat.asking;
  readonly chatError = this.chat.error;
  readonly needsModel = this.chat.needsModel;
  readonly turns = this.chat.turns;
  readonly answer = this.chat.answer;
  readonly withPhoto = signal(true);
  protected readonly waited = computed(() => {
    const s = this.chat.waited();
    return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
  });
  protected readonly slow = computed(() => this.chat.waited() >= 20);
  readonly prompts = computed(() =>
    this.about()
      ? this.photo() && this.withPhoto() && !this.photoProblem()
        ? ['How does this plant look?', 'What is wrong with these leaves?', 'Is it ready to prune?']
        : ['Does this plant need anything today?', 'How often should I water it now?']
      : [
          'What needs me most this week?',
          'Which plants should I water, and why?',
          'What should I watch for this month?',
          'What might ripen next?',
        ],
  );
  constructor() {
    inject(DestroyRef).onDestroy(() => (this.alive = false));
  }
  reset(): void {
    this.chat.reset();
  }
  cancelQuestion(): void {
    this.chat.cancel();
  }
  /** Enter sends; Shift+Enter, or Enter inside an input method, does not. */
  protected enter(ev: Event): void {
    const key = ev as KeyboardEvent;
    if (key.shiftKey || key.isComposing) return;
    ev.preventDefault();
    void this.ask();
  }
  async ask(prompt?: string): Promise<void> {
    if (this.asking()) return;
    let question = (prompt ?? this.question()).trim();
    const photo = this.withPhoto() && !this.photoProblem() ? this.photo() : null;
    const about = this.about();
    if (
      about &&
      !photo &&
      question.length >= 3 &&
      !question.toLowerCase().includes(about.toLowerCase())
    )
      question = `About ${about}: ${question}`;
    await this.chat.ask(question, photo);
    if (!this.alive) return;
    afterNextRender(
      () => {
        if (this.alive && this.open() && !this.asking()) this.showLatest();
      },
      { injector: this.injector },
    );
  }
  private showLatest(): void {
    document.getElementById('garden-question')?.focus({ preventScroll: true });
    document.querySelector('.chat-log > li:last-child')?.scrollIntoView({ block: 'start' });
  }
}
