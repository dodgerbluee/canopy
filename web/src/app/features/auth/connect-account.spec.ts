import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { ConnectAccountPage } from './connect-account';

describe('ConnectAccountPage', () => {
  const request = vi.fn();
  beforeEach(() => {
    request.mockReset().mockResolvedValue({ username: 'sam', provider: 'Garden ID' });
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: AccountsClient, useValue: { request } }],
    });
  });
  async function render() {
    const fixture = TestBed.createComponent(ConnectAccountPage);
    const settle = async () => {
      await new Promise((done) => setTimeout(done));
      fixture.detectChanges();
    };
    fixture.detectChanges();
    await settle();
    const root = fixture.nativeElement as HTMLElement;
    const go = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    return { page: fixture.componentInstance, root, go, settle };
  }

  it('names the account, connects it with its password and opens the garden', async () => {
    const { page, root, go } = await render();
    expect(root.textContent!.replace(/\s+/g, ' ')).toContain(
      'An account named sam already exists. Enter its password to connect it.',
    );
    await page.connect();
    expect(page.error()).toContain('Enter the password');
    expect(request).toHaveBeenCalledTimes(1);
    page.password = 'sam-passphrase';
    vi.spyOn(TestBed.inject(SessionService), 'refresh').mockResolvedValue('authed');
    await page.connect();
    expect(request).toHaveBeenLastCalledWith('oidc/connect', 'POST', {
      password: 'sam-passphrase',
    });
    expect(go).toHaveBeenCalledWith('/');
    expect(page.password).toBe('');
  });

  it('keeps the form after a wrong password and forgets what was typed', async () => {
    const { page, root, go, settle } = await render();
    page.password = 'wrong';
    request.mockRejectedValueOnce(new Error('That password is not right.'));
    await page.connect();
    await settle();
    expect(root.querySelector('[role=alert]')?.textContent).toBe('That password is not right.');
    expect(root.querySelector('form')).not.toBeNull();
    expect(page.password).toBe('');
    expect(go).not.toHaveBeenCalled();
  });

  it('offers only the way back once the offer is over', async () => {
    request.mockRejectedValue(new Error('This has expired or was already used.'));
    const { root } = await render();
    expect(root.querySelector('form')).toBeNull();
    expect(root.textContent).toContain('expired or was already used');
    expect(root.querySelector('a[href="/login"]')).not.toBeNull();
  });

  it('cancels on the server and returns to sign-in, even when it cannot be reached', async () => {
    const { page, go } = await render();
    request.mockRejectedValueOnce(new Error('offline'));
    await page.cancel();
    expect(request).toHaveBeenLastCalledWith('oidc/connect', 'DELETE');
    expect(go).toHaveBeenCalledWith('/login');
  });
});
