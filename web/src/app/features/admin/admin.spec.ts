import { ChangeDetectorRef } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { instanceAdminGuard } from '../../core/auth/guard';
import { SessionService } from '../../core/auth/session';
import { MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { AdminLogs } from './logs';
import { AdminSignIn } from './sign-in';
import { AdminUsers } from './users';

const PROVIDER = {
  displayName: 'Garden SSO',
  issuer: 'https://auth.example.com',
  clientId: 'canopy',
  hasSecret: true,
  enabled: true,
  autoJoin: false,
  revision: 3,
  callbackUrl: 'https://garden.example.com/api/auth/oidc/callback',
};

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
    request.mockResolvedValue(PROVIDER);
    const { fixture, page, root } = await render(AdminSignIn);
    expect(root.textContent).toContain('Saved, encrypted');
    expect(root.textContent).toContain(PROVIDER.callbackUrl);
    page.edit();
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
    request.mockResolvedValue(PROVIDER);
    const { page } = await render(AdminSignIn);
    page.edit();
    page.draft.issuer = 'https://elsewhere.example.com';
    request.mockRejectedValueOnce(new Error('That address was not found.'));
    await page.testDraft();
    expect(page.formError()).toBe('That address was not found.');
    request.mockResolvedValueOnce({ message: 'Canopy can reach this provider.' });
    await page.testDraft();
    expect(request).toHaveBeenLastCalledWith(
      'oidc/test',
      'POST',
      expect.objectContaining({ issuer: 'https://elsewhere.example.com' }),
    );
    expect(page.draftResult()).toContain('can reach');
    expect(page.open()).toBe(true);
    expect(page.settings()?.issuer).toBe(PROVIDER.issuer);
  });

  it('asks for your own password only to trust a provider anew', async () => {
    signInAs(OWNER);
    request.mockResolvedValue(PROVIDER);
    const { fixture, page } = await render(AdminSignIn);
    const asks = (change: object) => {
      page.edit();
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
    page.settings.set({ ...PROVIDER, enabled: false });
    expect(asks({ enabled: false })).toBe(false);
    expect(asks({ enabled: true })).toBe(true);
    page.settings.set({ ...PROVIDER, revision: 0 });
    expect(asks({})).toBe(true);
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
    request.mockResolvedValue({ ...PROVIDER, issuer: '', revision: 0 });
    const { root } = await render(AdminSignIn);
    expect(root.textContent).toContain('Add provider');
    expect(root.textContent).not.toContain('Garden SSO');
  });

  it('follows the log, stops while paused, and filters by level', async () => {
    vi.useFakeTimers();
    signInAs(OWNER);
    request.mockResolvedValue({
      entries: [{ time: '2026-12-01T00:00:00Z', level: 'ERROR', message: 'boom', detail: 'why' }],
    });
    const fixture = TestBed.createComponent(AdminLogs);
    fixture.detectChanges();
    await vi.advanceTimersByTimeAsync(4100);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('boom');
    expect(request).toHaveBeenCalledTimes(2);
    fixture.componentInstance.live.set(false);
    await vi.advanceTimersByTimeAsync(9000);
    expect(request).toHaveBeenCalledTimes(2);
    fixture.componentInstance.show('ERROR');
    expect(request).toHaveBeenLastCalledWith('logs?level=ERROR');
    fixture.destroy();
  });
});
