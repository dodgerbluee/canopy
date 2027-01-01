import { TestBed } from '@angular/core/testing';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GraphQLClient } from '../../core/graphql/client';
import { IntegrationSettings } from './integration-settings';

const status = { source: 'NONE', on: false, hasSecret: false, revision: 0, error: null };
const none = {
  email: { host: '', port: 587, username: '', from: '', to: '', status },
  plantNet: { status },
};
const mail = {
  host: 'mail.example.com',
  port: 587,
  username: 'garden',
  from: 'garden@example.com',
  to: 'robin@example.com',
  status: { source: 'APP', on: true, hasSecret: true, revision: 3, error: null },
};

const ok = (data: object) => ({ kind: 'ok', errors: [], data });

describe('IntegrationSettings', () => {
  const query = vi.fn();
  const mutate = vi.fn();
  beforeEach(() => {
    query.mockReset().mockResolvedValue(ok({ integrations: none }));
    mutate.mockReset();
    TestBed.configureTestingModule({
      providers: [{ provide: GraphQLClient, useValue: { query, mutate } }],
    });
  });
  afterEach(() => TestBed.resetTestingModule());

  async function render() {
    const fixture = TestBed.createComponent(IntegrationSettings);
    const settle = async () => {
      fixture.detectChanges();
      await fixture.whenStable();
      await new Promise((done) => setTimeout(done));
      fixture.detectChanges();
    };
    await settle();
    const button = (name: string) =>
      [...document.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name,
      );
    const press = async (name: string) => {
      button(name)!.click();
      await settle();
    };
    const type = (id: string, value: string) => {
      const input = document.getElementById(id) as HTMLInputElement;
      input.value = value;
      input.dispatchEvent(new Event('input', { bubbles: true }));
    };
    return { root: fixture.nativeElement as HTMLElement, button, press, type, settle };
  }

  it('offers to set up what nobody has set up', async () => {
    const { root, button } = await render();
    expect(root.textContent).toContain('Off');
    expect(button('Set up Email')).toBeTruthy();
    expect(button('Test Email')).toBeUndefined();
    expect(button('Remove Email')).toBeUndefined();
  });

  it('tests unsaved values, shows the reason and keeps them', async () => {
    mutate.mockResolvedValue(
      ok({
        testEmailIntegration: {
          result: { succeeded: false, message: 'The mail server did not accept the To address.' },
          problems: [],
        },
      }),
    );
    const { press, type } = await render();
    await press('Set up Email');
    type('mail-host', 'mail.example.com');
    type('service-secret', 'made-up');
    await press('Test');
    expect(mutate.mock.calls[0][1].input).toMatchObject({
      host: 'mail.example.com',
      password: 'made-up',
      on: true,
      expectedRevision: 0,
    });
    expect(document.querySelector('.test')!.textContent).toContain('did not accept the To address');
    expect((document.getElementById('mail-host') as HTMLInputElement).value).toBe(
      'mail.example.com',
    );
  });

  it('keeps the saved password unless a new one is typed, and never shows it', async () => {
    query.mockResolvedValue(ok({ integrations: { ...none, email: mail } }));
    mutate.mockResolvedValue(
      ok({ saveEmailIntegration: { integrations: { ...none, email: mail }, problems: [] } }),
    );
    const { press } = await render();
    await press('Edit Email');
    expect((document.getElementById('service-secret') as HTMLInputElement).value).toBe('');
    expect(document.getElementById('service-secret-hint')!.textContent).toContain(
      'Leave blank to keep it',
    );
    await press('Save');
    expect(mutate.mock.calls[0][1].input).toMatchObject({ password: '', expectedRevision: 3 });
    expect(document.getElementById('service-secret')).toBeNull();
  });

  it('keeps the form open when saving is refused', async () => {
    mutate.mockResolvedValue(
      ok({
        savePlantNetIntegration: {
          integrations: null,
          problems: [{ code: 'VALIDATION', field: 'apiKey', message: 'Enter your key.' }],
        },
      }),
    );
    const { press } = await render();
    await press('Set up Pl@ntNet');
    await press('Save');
    expect(document.querySelector('form [role="alert"]')!.textContent).toContain('Enter your key.');
  });

  it('says what is wrong, and that the server set it up', async () => {
    const broken = { ...status, source: 'SERVER', on: true, error: 'The last email was not sent.' };
    query.mockResolvedValue(ok({ integrations: { ...none, email: { ...mail, status: broken } } }));
    const { root, button } = await render();
    expect(root.querySelector('.badge-bad')!.textContent).toBe('Error');
    expect(root.textContent).toContain('The last email was not sent.');
    expect(root.textContent).toContain('Set on the server');
    expect(button('Remove Email')).toBeUndefined();
  });
});
