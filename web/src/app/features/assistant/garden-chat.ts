import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  Injector,
  computed,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  untracked,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { UiPhoto } from '../../ui/photo';
import type { DialogAction } from '../../ui/dialog';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { promptsFor } from './garden-assistant';
import { GardenConversation, type ChatPhoto } from './garden-conversation';

/** The window onto the garden's one conversation: a panel beside the page, or a
 * modal when expanded. A phone has no room beside the page, so it is always modal. */
@Component({
  selector: 'garden-chat-dialog',
  imports: [FormsModule, NgTemplateOutlet, RouterLink, UiEntryDialog, UiIcon, UiPhoto],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './garden-chat.html',
  styleUrls: ['../seasons/seasons-dialogs.css', './garden-chat.css'],
})
export class GardenChatDialog {
  readonly open = input(false);
  readonly expanded = model(false);
  readonly dismissed = output<void>();
  /** The plant this page is about, so a question need not name it. */
  readonly about = input('');
  /** A photo the question may be about, and why it cannot be used right now. */
  readonly photo = input<ChatPhoto | null>(null);
  readonly photoProblem = input<string | null>(null);
  /** Openers for the page the owner is on. */
  readonly openers = input<string[]>([]);
  private readonly chat = inject(GardenConversation);
  private readonly injector = inject(Injector);
  private alive = true;
  protected readonly roomy = signal(true);
  protected readonly docked = computed(() => this.roomy() && !this.expanded());
  protected readonly dock: DialogAction = {
    label: 'Move to the side',
    icon: 'dock',
    run: () => this.expanded.set(false),
  };
  protected readonly description = computed(() =>
    this.about()
      ? `About ${this.about()}, or anything in your garden.`
      : 'Ask anything about your garden.',
  );
  /** What had focus before the chat opened, in whichever form it opened. */
  private opener: HTMLElement | null = null;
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
      : this.openers().length
        ? this.openers()
        : promptsFor(''),
  );
  constructor() {
    const destroyed = inject(DestroyRef);
    destroyed.onDestroy(() => (this.alive = false));
    const wide = globalThis.matchMedia?.('(min-width: 768px)');
    if (wide) {
      const update = () => this.roomy.set(wide.matches);
      update();
      wide.addEventListener('change', update);
      destroyed.onDestroy(() => wide.removeEventListener('change', update));
    }
    effect(() => {
      const open = this.open();
      const docked = this.docked();
      untracked(() => this.moveFocus(open, docked));
    });
  }
  /** The modal takes focus itself; the panel and the way back are ours. */
  private moveFocus(open: boolean, docked: boolean): void {
    if (open) {
      this.opener ??= document.activeElement as HTMLElement | null;
      if (docked) this.afterRender(() => document.getElementById('garden-question')?.focus());
    } else if (this.opener) {
      const opener = this.opener;
      this.opener = null;
      this.afterRender(() => opener.isConnected && opener.focus());
    }
  }
  private afterRender(run: () => void): void {
    afterNextRender(() => this.alive && run(), { injector: this.injector });
  }
  /** A followed link shows its page: the modal would cover it, the panel does not. */
  protected followed(): void {
    if (!this.docked()) this.dismissed.emit();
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
    this.afterRender(() => {
      if (this.open() && !this.asking()) this.showLatest();
    });
  }
  private showLatest(): void {
    document.getElementById('garden-question')?.focus({ preventScroll: true });
    document.querySelector('.chat-log > li:last-child')?.scrollIntoView({ block: 'start' });
  }
}
