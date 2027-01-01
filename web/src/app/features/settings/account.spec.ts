import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient, type GardenUser } from '../../core/auth/accounts';
import { CONNECTION, MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { AccountSettings } from './account';

describe('AccountSettings', () => {
  const request = vi.fn();
  beforeEach(() => {
    request.mockReset();
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: AccountsClient, useValue: { request } }],
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  async function render(user: GardenUser) {
    signInAs(user);
    request.mockImplementation(async (path: string) =>
      path === 'me'
        ? user
        : {
            setupRequired: false,
            providers: [{ id: 'p1', identifier: 'garden-id', name: 'Garden ID' }],
          },
    );
    const f = TestBed.createComponent(AccountSettings);
    await f.whenStable();
    f.detectChanges();
    request.mockReset();
    const root = f.nativeElement as HTMLElement;
    const button = (name: string) =>
      [...root.querySelectorAll('button')].find(
        (b) => (b.getAttribute('aria-label') ?? b.textContent?.trim()) === name,
      );
    return { f, page: f.componentInstance, root, button };
  }

  it('connects only after the password, and says why it was refused', async () => {
    const { page, button } = await render(MEMBER);
    const go = vi.fn();
    vi.stubGlobal('location', { assign: go });
    button('Connect Garden ID')!.click();
    expect(page.linking()?.what).toBe('connect');
    expect(request).not.toHaveBeenCalled();
    await page.confirmLink();
    expect(page.formError()).toBe('Enter your current password.');
    expect(request).not.toHaveBeenCalled();
    page.linkPassword = 'wrong';
    request.mockRejectedValueOnce(new Error('That password is not right.'));
    await page.confirmLink();
    expect(page.formError()).toBe('That password is not right.');
    expect(page.linking()?.what).toBe('connect');
    page.linkPassword = 'helper-passphrase';
    request.mockResolvedValue({ url: 'https://auth.example.com/authorize' });
    await page.confirmLink();
    expect(request).toHaveBeenLastCalledWith('oidc/link', 'POST', {
      providerId: 'p1',
      currentPassword: 'helper-passphrase',
    });
    expect(go).toHaveBeenCalledWith('https://auth.example.com/authorize');
    expect(page.linkPassword).toBe('');
  });

  it('disconnects only after the password', async () => {
    const { page, root, button } = await render({
      ...MEMBER,
      connections: [
        CONNECTION,
        {
          ...CONNECTION,
          providerId: 'p2',
          provider: 'Old login',
          enabled: false,
          connectedAt: null,
        },
      ],
    });
    const rows = [...root.querySelectorAll('tbody tr')].map((r) =>
      r.textContent!.replace(/\s+/g, ' ').trim(),
    );
    expect(rows).toEqual([
      'Garden ID Dec 5, 2026 Not yet Disconnect',
      'Old login Off Before this was recorded Not yet Disconnect',
    ]);
    expect(button('Connect Garden ID')).toBeUndefined();
    button('Disconnect Old login')!.click();
    page.linkPassword = 'helper-passphrase';
    request.mockResolvedValue({ disconnected: true });
    await page.confirmLink();
    expect(request).toHaveBeenCalledWith('oidc/unlink', 'POST', {
      providerId: 'p2',
      currentPassword: 'helper-passphrase',
    });
    expect(page.linking()).toBeNull();
  });

  it('says when nothing is connected, and leaves it all out without providers', async () => {
    const { f, page, root } = await render(MEMBER);
    expect(root.textContent).toContain('You have not connected any yet.');
    page.providers.set([]);
    f.detectChanges();
    expect(root.textContent).not.toContain('Single sign-on');
  });

  it('shows connections without buttons to someone without a password', async () => {
    const { root, button } = await render({
      ...MEMBER,
      hasPassword: false,
      connections: [CONNECTION],
    });
    expect(root.textContent).toContain('You sign in through Garden ID.');
    expect(root.querySelectorAll('tbody tr').length).toBe(1);
    expect(button('Disconnect Garden ID')).toBeUndefined();
  });

  it('offers advice, not forms, to someone without a password', async () => {
    const { root, button } = await render({ ...MEMBER, hasPassword: false });
    expect(root.textContent).toContain('Ask an instance admin to set a password for you.');
    for (const name of ['Connect Garden ID', 'Change password', 'Edit profile'])
      expect(button(name)).toBeUndefined();
  });

  it('sends an instance admin without a password to someone else', async () => {
    const { root } = await render({ ...OWNER, primary: false, hasPassword: false });
    expect(root.textContent).toContain('Ask another instance admin');
    expect(root.textContent).toContain('admin owner recover');
  });
});
