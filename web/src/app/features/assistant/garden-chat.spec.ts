import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient } from '../../core/graphql/client';
import { GardenChatDialog } from './garden-chat';

const reply = (answer: string | null, problems: unknown[] = []) => ({
  kind: 'ok',
  errors: [],
  data: { chatGarden: { answer, sources: [], plantIds: [], problems } },
});
describe('garden chat', () => {
  let mutate: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    // a wide screen, whatever an earlier spec in this worker left behind
    vi.stubGlobal('matchMedia', () => ({
      matches: true,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
    }));
    mutate = vi.fn();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: GraphQLClient, useValue: { mutate } }],
    });
  });
  afterEach(() => {
    TestBed.resetTestingModule();
    vi.unstubAllGlobals();
  });
  const create = () => TestBed.createComponent(GardenChatDialog).componentInstance;

  it('sends the conversation so follow-ups make sense', async () => {
    const c = create();
    mutate
      .mockResolvedValueOnce(reply('Water the fig.'))
      .mockResolvedValueOnce(reply('It is dry.'));
    await c.ask('What needs water?');
    await c.ask('Why?!');
    expect(mutate.mock.calls[0][1].history).toEqual([]);
    expect(mutate.mock.calls[1][1].history).toEqual([
      { mine: true, text: 'What needs water?' },
      { mine: false, text: 'Water the fig.' },
    ]);
    expect(c.turns()).toHaveLength(2);
  });
  it('returns a failed question for another try and keeps earlier answers', async () => {
    const c = create();
    mutate.mockResolvedValueOnce(reply('First.')).mockResolvedValueOnce({ kind: 'network' });
    await c.ask('First question');
    await c.ask('Second question');
    expect(c.turns()).toHaveLength(1);
    expect(c.question()).toBe('Second question');
    expect(c.chatError()).not.toBe('');
  });
  it('points to settings when no model is connected', async () => {
    const c = create();
    mutate.mockResolvedValue(
      reply(null, [{ code: 'CAPABILITY_UNAVAILABLE', message: 'No text model is connected.' }]),
    );
    await c.ask('Anything wrong?');
    expect(c.needsModel()).toBe(true);
    expect(c.chatError()).toBe('No text model is connected.');
  });
  it('keeps the conversation while the app is open and clears it on sign-out', async () => {
    mutate.mockResolvedValue(reply('Water the fig.'));
    const first = TestBed.createComponent(GardenChatDialog);
    await first.componentInstance.ask('What needs water?');
    first.destroy();
    const again = TestBed.createComponent(GardenChatDialog);
    expect(again.componentInstance.turns()).toHaveLength(1);
    TestBed.inject(SessionService).state.set('anon');
    TestBed.tick();
    expect(again.componentInstance.turns()).toEqual([]);
  });
  it('sits beside the page, expands to a modal and keeps the draft', async () => {
    const f = TestBed.createComponent(GardenChatDialog);
    const closed = vi.fn();
    f.componentInstance.dismissed.subscribe(closed);
    f.componentRef.setInput('open', true);
    await f.whenStable();
    const panel = () => (f.nativeElement as HTMLElement).querySelector('.chat-panel');
    const modal = () => document.querySelector('.cdk-overlay-container [aria-modal="true"]');
    const press = async (root: Element | null, name: string) => {
      root!.querySelector<HTMLButtonElement>(`[aria-label="${name}"]`)!.click();
      await f.whenStable();
    };
    expect(panel()?.getAttribute('aria-modal')).toBeNull();
    expect(modal()).toBeNull();
    f.componentInstance.question.set('Why is the fig');
    await press(panel(), 'Expand');
    expect(panel()).toBeNull();
    expect(modal()?.querySelector('textarea')?.value).toBe('Why is the fig');
    await press(modal(), 'Move to the side');
    expect(modal()).toBeNull();
    expect(panel()?.querySelector('textarea')?.value).toBe('Why is the fig');
    expect(closed).not.toHaveBeenCalled();
    await press(panel(), 'Close');
    expect(closed).toHaveBeenCalledOnce();
  });
  it('lets a slow answer arrive after the dialog is gone', async () => {
    let finish!: (v: unknown) => void;
    mutate.mockReturnValue(new Promise((r) => (finish = r)));
    const f = TestBed.createComponent(GardenChatDialog);
    const asked = f.componentInstance.ask('What needs water?');
    f.destroy();
    finish(reply('The fig.'));
    await asked;
    expect(create().answer()?.answer).toBe('The fig.');
  });
  it('sends a chosen photo, shows it and can leave it out', async () => {
    mutate.mockResolvedValue(reply('Yellow leaves.'));
    const f = TestBed.createComponent(GardenChatDialog);
    f.componentRef.setInput('about', 'Fig');
    f.componentRef.setInput('photo', { id: 'ph1', assetId: 'a1', plantName: 'Fig' });
    const c = f.componentInstance;
    await c.ask('What is wrong?');
    expect(mutate.mock.calls[0][1]).toMatchObject({ question: 'What is wrong?', photoId: 'ph1' });
    expect(c.turns()[0].photo?.assetId).toBe('a1');
    c.withPhoto.set(false);
    await c.ask('Water it?');
    expect(mutate.mock.calls[1][1].photoId).toBeUndefined();
    expect(mutate.mock.calls[1][1].question).toBe('About Fig: Water it?');
    f.componentRef.setInput('photoProblem', 'The selected model needs image support.');
    c.withPhoto.set(true);
    await c.ask('And now?');
    expect(mutate.mock.calls[2][1].photoId).toBeUndefined();
  });
});
