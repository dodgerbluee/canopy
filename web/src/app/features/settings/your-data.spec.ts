import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { GraphQLClient } from '../../core/graphql/client';
import { ok } from '../garden/watch-fixture';
import { YourData } from './your-data';

describe('YourData', () => {
  const request = vi.fn();
  const query = vi.fn();
  const mutate = vi.fn();
  beforeEach(() => {
    [request, query, mutate].forEach((f) => f.mockReset());
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: () => {} }));
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: AccountsClient, useValue: { request } },
        { provide: GraphQLClient, useValue: { query, mutate } },
      ],
    });
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  function render() {
    const f = TestBed.createComponent(YourData);
    f.detectChanges();
    return { f, page: f.componentInstance, root: f.nativeElement as HTMLElement };
  }

  it('waits for an export, then offers the download', async () => {
    vi.useFakeTimers();
    signInAs(OWNER);
    mutate.mockResolvedValue(ok({ requestExport: { exportJob: { id: 'e1' }, problems: [] } }));
    query
      .mockResolvedValueOnce(ok({ exportJob: { state: 'RUNNING' } }))
      .mockResolvedValue(ok({ exportJob: { state: 'READY', expiresAt: '2027-01-01T00:00:00Z' } }));
    const { f, page, root } = render();
    const done = page.exportGarden();
    await vi.advanceTimersByTimeAsync(0);
    f.detectChanges();
    expect(root.textContent).toContain('Preparing your export');
    await vi.advanceTimersByTimeAsync(2100);
    await done;
    f.detectChanges();
    expect(root.querySelector('a')?.getAttribute('href')).toBe('/api/exports/e1/download');
  });

  it('says when an export failed, and lets you try again', async () => {
    signInAs(OWNER);
    mutate.mockResolvedValue(ok({ requestExport: { exportJob: { id: 'e1' }, problems: [] } }));
    query.mockResolvedValue(ok({ exportJob: { state: 'FAILED' } }));
    const { page } = render();
    await page.exportGarden();
    expect(page.error()).toContain('did not finish');
    expect(page.exporting()).toBe(false);
  });

  it('leaves exporting to the garden’s admins', () => {
    signInAs(MEMBER);
    const { root } = render();
    expect(root.textContent).toContain('An admin of this garden can export it');
    expect(root.textContent).not.toContain('Export garden');
  });

  it('explains why the first account stays', () => {
    signInAs(OWNER);
    const { root } = render();
    expect(root.textContent).toContain('holds the garden');
    expect(root.textContent).not.toContain('Delete account');
  });

  it('says who can help when there is no password to confirm with', () => {
    signInAs({ ...MEMBER, hasPassword: false, oidcLinked: true });
    const { root } = render();
    expect(root.textContent).toContain('Ask an instance admin to set a password for you.');
    expect(root.querySelector('.btn-danger')).toBeNull();
  });

  it('deletes your account only with your password, then signs you out', async () => {
    signInAs(MEMBER);
    const { page } = render();
    const go = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    const out = vi.spyOn(TestBed.inject(SessionService), 'logout').mockResolvedValue();
    page.ask();
    await page.remove();
    expect(request).not.toHaveBeenCalled();
    page.password = 'wrong';
    request.mockRejectedValueOnce(new Error('Invalid credentials'));
    await page.remove();
    expect(page.formError()).toBe('Invalid credentials');
    expect(out).not.toHaveBeenCalled();
    page.password = 'helper-passphrase';
    request.mockResolvedValue({ removed: true });
    await page.remove();
    expect(request).toHaveBeenLastCalledWith('me', 'DELETE', {
      currentPassword: 'helper-passphrase',
    });
    expect(out).toHaveBeenCalled();
    expect(go).toHaveBeenCalledWith('/login');
    expect(page.password).toBe('');
  });
});
