import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { SessionService } from '../../core/auth/session';
import { AccountSettings } from './account';
import { PeopleSettings } from './people';

const invite = {
  id: 'i1',
  role: 'MEMBER',
  createdBy: 'Robin',
  createdAt: '2026-12-01T00:00:00Z',
  expiresAt: '2026-12-08T00:00:00Z',
};

describe('people and account settings', () => {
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
      providers: [
        provideRouter([]),
        {
          provide: ActivatedRoute,
          useValue: { snapshot: { queryParamMap: convertToParamMap({}) } },
        },
        { provide: AccountsClient, useValue: { request } },
      ],
    });
  });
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

  it('lets a member see who is here, and change nobody', async () => {
    signInAs(MEMBER);
    request.mockResolvedValue({ people: [OWNER, MEMBER], invites: [] });
    const { root } = await render(PeopleSettings);
    expect(root.textContent).toContain('owner');
    expect(root.textContent).not.toContain('Robin');
    expect(root.textContent).toContain('Instance admin');
    expect(root.querySelectorAll('select, button').length).toBe(0);
  });

  it('protects instance admins from a garden admin who is not one', async () => {
    signInAs({ ...MEMBER, role: 'ADMIN' });
    request.mockResolvedValue({
      people: [OWNER, { ...MEMBER, role: 'ADMIN' }, { ...MEMBER, id: 'x', username: 'sam' }],
      invites: [invite],
    });
    const { root } = await render(PeopleSettings);
    expect(root.querySelector('[aria-label="Role of owner"]')).toBeNull();
    expect(root.querySelector('[aria-label="Role of sam"]')).not.toBeNull();
    expect(root.textContent).toMatch(/Remove\s+sam/);
    expect(root.textContent).not.toMatch(/Remove\s+helper/);
    expect(root.textContent).toContain('Invite to join as a user');
  });

  it('asks before any role changes, and keeps the old one on screen', async () => {
    signInAs(OWNER);
    request.mockResolvedValue({ people: [OWNER, MEMBER], invites: [] });
    const { fixture, page, root } = await render(PeopleSettings);
    const choose = async (name: string, value: string) => {
      const field = root.querySelector<HTMLSelectElement>(`[aria-label="Role of ${name}"]`)!;
      field.value = value;
      field.dispatchEvent(new Event('change'));
      await new Promise((done) => setTimeout(done));
      fixture.detectChanges();
      return field;
    };
    request.mockClear();
    expect((await choose(MEMBER.username, 'ADMIN')).value).toBe('MEMBER');
    expect(document.body.textContent).toContain('Make helper an admin?');
    expect(document.body.textContent).toContain('They are signed out');
    expect(request).not.toHaveBeenCalled();
    request.mockRejectedValueOnce(new Error('No.'));
    await page.confirmRole();
    expect(page.formError()).toBe('No.');
    expect(page.changing()?.role).toBe('ADMIN');
    page.changing.set(null);
    fixture.detectChanges();
    request.mockClear();
    expect((await choose(OWNER.username, 'MEMBER')).value).toBe('ADMIN');
    expect(request).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain('Stop being an admin?');
  });

  it('shows what the server kept when it refuses a role', async () => {
    signInAs(OWNER);
    request.mockResolvedValue({ people: [OWNER, MEMBER], invites: [] });
    const { page } = await render(PeopleSettings);
    request.mockRejectedValueOnce(new Error('Keep at least one admin.'));
    await page.setRole(OWNER, 'MEMBER');
    expect(page.formError()).toBe('Keep at least one admin.');
    expect(request.mock.lastCall).toEqual(['garden']);
    expect(page.busy()).toBe(false);
  });

  it('puts the secret part of an invite after the #, where servers never see it', async () => {
    signInAs(OWNER);
    request.mockResolvedValue({ people: [], invites: [] });
    const { page } = await render(PeopleSettings);
    page.invite();
    page.role = 'ADMIN';
    request.mockResolvedValueOnce({ invite, token: 'secret-token' });
    await page.createLink();
    expect(request).toHaveBeenCalledWith('garden/invites', 'POST', { role: 'ADMIN' });
    expect(new URL(page.link()).pathname).toBe('/invite');
    expect(new URL(page.link()).hash).toBe('#secret-token');
  });

  it('asks for your password only when the username or email changes', async () => {
    signInAs(MEMBER);
    request.mockImplementation(async (path: string) =>
      path === 'options'
        ? {
            setupRequired: false,
            providers: [{ id: 'p1', identifier: 'garden-id', name: 'Garden SSO' }],
          }
        : MEMBER,
    );
    const { page, root } = await render(AccountSettings);
    expect(root.textContent).toContain('Garden SSO');
    page.editProfile(MEMBER);
    page.profile.username = 'gardener';
    await page.saveProfile();
    expect(page.formError()).toContain('current password');
    expect(request).not.toHaveBeenCalledWith('me', 'PUT', expect.anything());
    page.profile.username = 'helper';
    page.profile.email = 'helper@example.com';
    await page.saveProfile();
    expect(page.formError()).toContain('current password');
    page.profile.email = '';
    request.mockResolvedValueOnce({ ...MEMBER, avatar: '/new' });
    await page.saveProfile();
    expect(page.profileOpen()).toBe(false);
    expect(TestBed.inject(SessionService).info()?.user?.avatar).toBe('/new');
  });

  it('keeps a refused password form open, and clears an accepted one', async () => {
    signInAs(MEMBER);
    request.mockImplementation(async (path: string) =>
      path === 'options' ? { setupRequired: false, providers: [] } : MEMBER,
    );
    const { page } = await render(AccountSettings);
    page.editPassword();
    page.passwords = {
      ...page.passwords,
      currentPassword: 'wrong',
      newPassword: 'a-new-passphrase',
      confirm: 'a-new-passphrasf',
    };
    await page.changePassword();
    expect(page.formError()).toContain('do not match');
    page.passwords.confirm = 'a-new-passphrase';
    request.mockRejectedValueOnce(new Error('Invalid credentials'));
    await page.changePassword();
    expect(page.passwordOpen()).toBe(true);
    vi.spyOn(TestBed.inject(SessionService), 'refresh').mockResolvedValue('authed');
    await page.changePassword();
    expect(page.passwordOpen()).toBe(false);
    expect(page.passwords.newPassword).toBe('');
  });
});
