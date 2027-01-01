import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, provideRouter } from '@angular/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { MEMBER, signInAs } from '../../core/auth/testing';
import { InvitePage } from './invite';

describe('InvitePage', () => {
  const request = vi.fn();
  beforeEach(() => {
    request.mockReset().mockImplementation(async (path: string) =>
      path === 'invite'
        ? { gardenName: 'Back garden', role: 'MEMBER', invitedBy: 'Robin' }
        : {
            setupRequired: false,
            providers: [{ id: 'p1', identifier: 'garden-id', name: 'Garden SSO' }],
          },
    );
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: AccountsClient, useValue: { request } },
        { provide: ActivatedRoute, useValue: { snapshot: { fragment: 'tok' } } },
      ],
    });
    TestBed.inject(SessionService).state.set('anon');
  });
  async function render() {
    const fixture = TestBed.createComponent(InvitePage);
    fixture.detectChanges();
    await new Promise((done) => setTimeout(done));
    fixture.detectChanges();
    return {
      fixture,
      page: fixture.componentInstance,
      root: fixture.nativeElement as HTMLElement,
    };
  }

  it('says who invited you to what, then makes the account and opens the garden', async () => {
    const { page, root } = await render();
    expect(root.textContent).toContain('Robin invited you to help with Back garden');
    expect(root.textContent).toContain('Continue with Garden SSO');
    page.draft = { username: ' Sam ', password: 'a-long-passphrase' };
    vi.spyOn(TestBed.inject(SessionService), 'refresh').mockResolvedValue('authed');
    const go = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    await page.join();
    expect(request).toHaveBeenCalledWith('invite/accept', 'POST', {
      displayName: 'sam',
      username: 'sam',
      password: 'a-long-passphrase',
      token: 'tok',
    });
    expect(go).toHaveBeenCalledWith('/');
  });

  it('explains a used link and offers no form', async () => {
    request.mockRejectedValue(new Error('This invite has expired or was already used.'));
    const { root } = await render();
    expect(root.textContent).toContain('already used');
    expect(root.querySelector('form')).toBeNull();
  });

  it('does not spend the invite on someone already signed in', async () => {
    signInAs(MEMBER);
    const { root } = await render();
    expect(root.textContent).toContain('You are signed in as helper');
    expect(root.querySelector('form')).toBeNull();
    expect(request.mock.calls.map((c) => c[0]).sort()).toEqual(['invite', 'options']);
  });
});
