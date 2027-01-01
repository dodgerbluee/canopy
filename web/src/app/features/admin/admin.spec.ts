import { ChangeDetectorRef } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient, type OIDCProvider } from '../../core/auth/accounts';
import { instanceAdminGuard } from '../../core/auth/guard';
import { SessionService } from '../../core/auth/session';
import { CONNECTION, MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { AdminLogs } from './logs';
import { AdminSignIn, removalText } from './sign-in';
import { AdminUsers } from './users';

const CALLBACK = 'https://garden.example.com/api/auth/oidc/callback';
const PROVIDER: OIDCProvider = {
  id: 'p1',
  displayName: 'Garden SSO',
  issuer: 'https://auth.example.com',
  clientId: 'canopy',
  hasSecret: true,
  scopes: 'openid,email',
  enabled: true,
  autoJoin: false,
  revision: 3,
  connected: 0,
  stranded: 0,
};
const withProviders = (...providers: OIDCProvider[]) => ({ callbackUrl: CALLBACK, providers });

describe('admin', () => {
  const request = vi.fn();
  afterEach(() => vi.unstubAllGlobals());
  beforeEach(() => {
    request.mockReset();
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: () => {},
      removeEventListener: () => {},
      removeListener: () => {},
      addListener: () => {},
    }));
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: AccountsClient, useValue: { request } }],
    });
  });
  afterEach(() => vi.useRealTimers());
  async function render<T>(type: new (...a: never[]) => T) {
    const fixture = TestBed.createComponent<T>(type as never);
    fixture.detectChanges();
    await new Promise((done) => setTimeout(done));
    fixture.detectChanges();
    return {
      fixture,
      page: fixture.componentInstance,
      root: fixture.nativeElement as HTMLElement,
    };
  }

  it('is for instance admins; a garden admin gets their settings instead', () => {
    const enter = () =>
      TestBed.runInInjectionContext(() => instanceAdminGuard({} as never, {} as never));
    signInAs(OWNER);
    expect(enter()).toBe(true);
    signInAs({ ...MEMBER, role: 'ADMIN' });
    expect(TestBed.inject(Router).serializeUrl(enter() as never)).toBe('/settings');
  });

  it('lists users with their role, access and last sign-in', async () => {
    signInAs(OWNER);
    request.mockResolvedValue([OWNER, { ...MEMBER, disabled: true }]);
    const { root } = await render(AdminUsers);
    const rows = [...root.querySelectorAll('li')].map((l) => l.textContent!.replace(/\s+/g, ' '));
    expect(rows[0]).toContain('Instance admin');
    expect(rows[0]).toContain('Last signed in');
    expect(rows[1]).toContain('Disabled');
    expect(rows[1]).toContain('Has not signed in yet');
  });

  it('keeps a refused form for correcting, and clears the password once saved', async () => {
    signInAs(OWNER);
    request.mockResolvedValue([OWNER]);
    const { page } = await render(AdminUsers);
    page.edit(null);
    Object.assign(page.draft, { username: 'sam', displayName: 'Sam', password: 'short' });
    await page.save();
    expect(page.formError()).toContain('at least 10');
    page.draft.password = 'a-long-passphrase';
    request.mockRejectedValueOnce(new Error('That username is taken.'));
    await page.save();
    expect(page.open()).toBe(true);
    expect(page.draft.username).toBe('sam');
    await page.save();
    expect(request).toHaveBeenCalledWith(
      'users',
      'POST',
      expect.objectContaining({ username: 'sam', instanceAdmin: false }),
    );
    expect(page.open()).toBe(false);
    expect(page.draft.password).toBe('');
  });

  // The dialog opens in an overlay, outside the page.
  const confirmField = () =>
    document.querySelector<HTMLInputElement>('input[name=currentPassword]');

  it('asks for your own password only to make an instance admin or replace a password', async () => {
    signInAs(OWNER);
    request.mockResolvedValue([OWNER, MEMBER]);
    const { fixture, page } = await render(AdminUsers);
    const asks = (change: object) => {
      Object.assign(page.draft, change);
      fixture.componentRef.injector.get(ChangeDetectorRef).markForCheck();
      fixture.detectChanges();
      return !!confirmField();
    };
    page.edit(null);
    expect(asks({ username: 'sam', password: 'a-long-passphrase' })).toBe(false);
    expect(asks({ role: 'ADMIN' })).toBe(false);
    expect(asks({ instanceAdmin: true })).toBe(true);
    page.edit(MEMBER);
    expect(asks({ role: 'ADMIN', disabled: true })).toBe(false);
    expect(asks({ password: 'a-long-passphrase' })).toBe(true);
    page.edit({ ...MEMBER, instanceAdmin: true });
    expect(asks({ displayName: 'Same' })).toBe(false);
    expect(asks({ instanceAdmin: false })).toBe(false);
  });

  it('sends your password once, keeps the form when it is wrong, and forgets it', async () => {
    signInAs(OWNER);
    request.mockResolvedValue([OWNER, MEMBER]);
    const { page } = await render(AdminUsers);
    page.edit(MEMBER);
    page.draft.password = 'a-long-passphrase';
    request.mockClear();
    await page.save();
    expect(page.formError()).toContain('your own current password');
    expect(request).not.toHaveBeenCalled();
    page.draft.currentPassword = 'wrong';
    request.mockRejectedValueOnce(new Error('That password is not right.'));
    await page.save();
    expect(page.open()).toBe(true);
    expect(page.formError()).toBe('That password is not right.');
    page.draft.currentPassword = 'my-own-passphrase';
    let sent = '';
    request.mockImplementationOnce(async (_path: string, _method: string, body: object) => {
      sent = JSON.stringify(body); // the draft is cleared afterwards
    });
    await page.save();
    expect(sent).toContain('"currentPassword":"my-own-passphrase"');
    expect(page.open()).toBe(false);
    expect(page.draft.currentPassword).toBe('');
  });

  it('tells an admin without a password who can set one', async () => {
    signInAs({ ...OWNER, hasPassword: false });
    request.mockResolvedValue([OWNER, MEMBER]);
    const { fixture, page } = await render(AdminUsers);
    page.edit(MEMBER);
    page.draft.instanceAdmin = true;
    fixture.componentRef.injector.get(ChangeDetectorRef).markForCheck();
    fixture.detectChanges();
    expect(confirmField()).toBeNull();
    expect(document.body.textContent).toContain('Ask another instance admin');
    request.mockClear();
    await page.save();
    expect(page.formError()).toContain('Ask another instance admin');
    expect(request).not.toHaveBeenCalled();
  });

  it('leaves Admin when you give up your own access', async () => {
    signInAs(OWNER);
    request.mockResolvedValue([OWNER]);
    const { page } = await render(AdminUsers);
    const go = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    vi.spyOn(TestBed.inject(SessionService), 'refresh').mockImplementation(async () => {
      signInAs({ ...OWNER, instanceAdmin: false });
      return 'authed';
    });
    page.edit(OWNER);
    page.draft.instanceAdmin = false;
    await page.save();
    expect(go).toHaveBeenCalledWith('/settings');
  });

  it('never shows or keeps the client secret', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(withProviders(PROVIDER));
    const { fixture, page, root } = await render(AdminSignIn);
    expect(root.textContent).toContain(CALLBACK);
    page.edit(PROVIDER);
    page.draft.clientSecret = 'private-secret';
    page.draft.currentPassword = 'my-own-passphrase';
    await page.save();
    expect(page.draft.currentPassword).toBe('');
    fixture.detectChanges();
    expect(page.draft.clientSecret).toBe('');
    expect(page.open()).toBe(false);
    expect(JSON.stringify(page.settings())).not.toContain('private-secret');
  });

  it('tests what is typed without saving it, and names the problem', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(withProviders(PROVIDER));
    const { fixture, page } = await render(AdminSignIn);
    page.edit(PROVIDER);
    page.draft.issuer = 'https://elsewhere.example.com';
    request.mockResolvedValueOnce({ works: false, reason: 'That address was not found.' });
    await page.testDraft();
    expect(page.tested()).toEqual({ works: false, text: 'That address was not found.' });
    request.mockRejectedValueOnce(new Error('Too many tests.'));
    await page.testDraft();
    expect(page.tested()).toEqual({ works: false, text: 'Too many tests.' });
    request.mockResolvedValueOnce({ works: null, reason: 'The address works.' });
    await page.testDraft();
    expect(page.tested()).toEqual({ works: null, text: 'The address works.' });
    request.mockResolvedValueOnce({ works: true, reason: '' });
    await page.testDraft();
    expect(request).toHaveBeenLastCalledWith(
      'oidc/providers/p1/test',
      'POST',
      expect.objectContaining({ issuer: 'https://elsewhere.example.com' }),
    );
    expect(page.tested()).toEqual({ works: true, text: 'It works' });
    fixture.detectChanges();
    expect(document.querySelector('.test .badge-good')?.textContent).toBe('It works');
    expect(page.open()).toBe(true);
    expect(page.settings()?.providers[0].issuer).toBe(PROVIDER.issuer);
  });

  it('asks for your own password only to trust a provider anew', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(withProviders(PROVIDER));
    const { fixture, page } = await render(AdminSignIn);
    let saved: OIDCProvider | null = PROVIDER;
    const asks = (change: object) => {
      page.edit(saved);
      Object.assign(page.draft, change);
      fixture.componentRef.injector.get(ChangeDetectorRef).markForCheck();
      fixture.detectChanges();
      return !!confirmField();
    };
    expect(asks({ displayName: 'Renamed', autoJoin: true })).toBe(false);
    expect(asks({ enabled: false })).toBe(false);
    expect(asks({ issuer: 'https://elsewhere.example.com' })).toBe(true);
    expect(asks({ clientId: 'other' })).toBe(true);
    expect(asks({ clientSecret: 'other' })).toBe(true);
    saved = { ...PROVIDER, enabled: false };
    expect(asks({ enabled: false })).toBe(false);
    expect(asks({ enabled: true })).toBe(true);
    saved = null;
    expect(asks({ displayName: 'Garden SSO' })).toBe(true);
    request.mockClear();
    await page.save();
    expect(page.formError()).toContain('your own current password');
    expect(request).not.toHaveBeenCalled();
    page.draft.currentPassword = 'my-own-passphrase';
    await page.testDraft();
    expect(JSON.stringify(request.mock.calls)).not.toContain('my-own-passphrase');
  });

  it('offers to add a provider when none is saved', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(withProviders());
    const { root } = await render(AdminSignIn);
    expect(root.textContent).toContain('Add provider');
    expect(root.textContent).not.toContain('Garden SSO');
    expect(root.textContent).toContain(CALLBACK);
    expect(root.querySelector('[aria-label="Copy callback address"]')).not.toBeNull();
  });

  const dialog = () => document.querySelector<HTMLElement>('[role=dialog]')!;
  const said = (el: Element | null) => el?.textContent?.replace(/\s+/g, ' ').trim();

  it('sets a provider up in three steps, named after what it does', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(withProviders(PROVIDER));
    const { fixture, page } = await render(AdminSignIn);
    page.edit(null);
    fixture.detectChanges();
    expect(said(dialog().querySelector('h2'))).toBe('Add provider');
    expect([...dialog().querySelectorAll('h3')].map(said)).toEqual([
      'Set up at your provider',
      'Bring back from your provider',
      'Finish here',
    ]);
    expect(said(dialog().querySelector('[type=submit]'))).toBe('Add provider');
    expect(page.draft).toMatchObject({
      displayName: '',
      scopes: 'openid,profile,email',
      autoJoin: false,
      enabled: true,
    });
    await page.save();
    expect(page.formError()).toBe('Enter the name on the button.');
    page.close();
    fixture.detectChanges();
    page.edit(PROVIDER);
    fixture.detectChanges();
    expect(said(dialog().querySelector('h2'))).toBe('Edit Garden SSO');
    expect(said(dialog().querySelector('[type=submit]'))).toBe('Save provider');
    expect(page.draft.scopes).toBe('openid,email');
  });

  it('says so when the saved client secret cannot be read', async () => {
    signInAs(OWNER);
    const broken = { ...PROVIDER, hasSecret: false };
    request.mockResolvedValue(withProviders(broken));
    const { fixture, page, root } = await render(AdminSignIn);
    expect(said(root.querySelector('.badge-bad'))).toBe('Error');
    expect(root.textContent).toContain('Press Edit and enter it again');
    page.edit(broken);
    fixture.detectChanges();
    expect(dialog().textContent).toContain('The saved one can’t be read any more. Enter it again.');
  });

  it('disconnects someone else’s single sign-on, and only when they have a password', async () => {
    signInAs(OWNER);
    const other = { ...CONNECTION, providerId: 'p2', provider: 'Work' };
    const linked = { ...MEMBER, connections: [CONNECTION, other] };
    request.mockResolvedValue([OWNER, linked]);
    const { fixture, page } = await render(AdminUsers);
    const button = (name = 'Garden ID') =>
      dialog().querySelector<HTMLButtonElement>(`[aria-label="Disconnect ${name}"]`);
    const open = (user: typeof MEMBER) => {
      page.edit(user);
      fixture.detectChanges();
    };
    open({ ...OWNER, connections: [CONNECTION] });
    expect(button()).toBeNull();
    open(MEMBER);
    expect(button()).toBeNull();
    open({ ...linked, hasPassword: false });
    expect(button()!.disabled).toBe(true);
    expect(dialog().textContent).toContain('Set a password first, or they can’t get in');
    open(linked);
    button()!.click();
    fixture.detectChanges();
    expect(document.body.textContent).toContain('Disconnect Garden ID for helper?');
    request.mockRejectedValueOnce(new Error('No.'));
    await page.disconnect();
    expect(page.disconnectError()).toBe('No.');
    await page.disconnect();
    expect(request).toHaveBeenCalledWith('users/member/oidc/p1', 'DELETE');
    fixture.detectChanges();
    expect(page.disconnecting()).toBeNull();
    expect(page.open()).toBe(true);
    expect(button()).toBeNull();
    expect(button('Work')).not.toBeNull();
  });

  it('lists every provider, and removes the one you chose', async () => {
    signInAs(OWNER);
    const work = { ...PROVIDER, id: 'p2', displayName: 'Work', autoJoin: true, connected: 1 };
    request.mockResolvedValue(withProviders({ ...PROVIDER, autoJoin: true }, work));
    const { fixture, page, root } = await render(AdminSignIn);
    expect(root.querySelector('[aria-label="Edit Garden SSO"]')).not.toBeNull();
    expect(root.textContent).toContain('sign in with Garden SSO or Work joins');
    expect(root.textContent).toContain('Open to 2 providers');
    // Someone connected since the page was opened.
    request.mockResolvedValue(withProviders(PROVIDER, { ...work, connected: 3, stranded: 2 }));
    await page.askRemove(work);
    fixture.detectChanges();
    expect(said(dialog().querySelector('h2'))).toBe('Remove Work?');
    expect(dialog().textContent).toContain('3 people are connected.');
    request.mockResolvedValue(withProviders(PROVIDER));
    await page.remove();
    expect(request).toHaveBeenCalledWith('oidc/providers/p2', 'DELETE');
    expect(page.settings()?.providers).toEqual([PROVIDER]);
    expect(page.deleting()).toBeNull();
  });

  it('says what removing a provider does to the people who use it', () => {
    const text = (connected: number, stranded = 0) =>
      removalText({ ...PROVIDER, connected, stranded });
    expect(text(0)).toBe('Nobody is connected to it. To pause it, turn it off in Edit.');
    expect(text(1)).toBe(
      '1 person is connected. Their connection is deleted, and they sign in with their password or another provider. Their account stays. To pause it, turn it off in Edit.',
    );
    expect(text(3)).toBe(
      '3 people are connected. Their connections are deleted, and they sign in with their password or another provider. Their accounts stay. To pause it, turn it off in Edit.',
    );
    expect(text(3, 1)).toContain(
      ' 1 of them has no other way to sign in. Set a password for them in Users first.',
    );
    expect(text(3, 2)).toContain(' 2 of them have no other way to sign in. Set a password');
  });

  it('copies the callback address in the form, or says to do it by hand', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    signInAs(OWNER);
    request.mockResolvedValue(withProviders(PROVIDER));
    const { fixture, page } = await render(AdminSignIn);
    page.edit(PROVIDER);
    fixture.detectChanges();
    vi.useFakeTimers();
    const box = dialog().querySelector('admin-callback-address')!;
    const button = box.querySelector('button')!;
    const press = async () => {
      button.click();
      await vi.advanceTimersByTimeAsync(0);
      fixture.detectChanges();
    };
    expect(said(box.querySelector('code'))).toBe(CALLBACK);
    expect(said(button)).toBe('Copy');
    await press();
    expect(writeText).toHaveBeenCalledWith(CALLBACK);
    expect(said(button)).toBe('Copied');
    await vi.advanceTimersByTimeAsync(2000);
    fixture.detectChanges();
    expect(said(button)).toBe('Copy');
    writeText.mockRejectedValueOnce(new Error('blocked'));
    await press();
    expect(said(button)).toBe('Copy');
    expect(said(box.querySelector('[role=status]'))).toContain('copy it yourself');
    Reflect.deleteProperty(navigator, 'clipboard');
  });

  it('follows the log, stops while paused, and filters by level', async () => {
    vi.useFakeTimers();
    signInAs(OWNER);
    request.mockResolvedValue({
      entries: [{ time: '2026-12-01T00:00:00Z', level: 'ERROR', message: 'boom', detail: 'why' }],
    });
    const fixture = TestBed.createComponent(AdminLogs);
    fixture.detectChanges();
    await vi.advanceTimersByTimeAsync(2100);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('boom');
    expect(request).toHaveBeenCalledTimes(2);
    fixture.componentInstance.live.set(false);
    await vi.advanceTimersByTimeAsync(9000);
    expect(request).toHaveBeenCalledTimes(2);
    fixture.componentInstance.show('ERROR');
    expect(request).toHaveBeenLastCalledWith('logs?level=ERROR');
    fixture.componentInstance.entries.set([]);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'No errors since the app started.',
    );
    fixture.destroy();
  });
});
