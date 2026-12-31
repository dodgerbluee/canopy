import { TestBed } from '@angular/core/testing';
import { Router, convertToParamMap, ActivatedRoute, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AccountsClient } from '../../core/auth/accounts';
import { MEMBER, OWNER, signInAs } from '../../core/auth/testing';
import { settingsHome } from '../../core/settings-home';
import { UiTheme } from '../../ui/theme';
import { SettingsPage } from './settings';

const workspace = {
  id: 'w1',
  displayName: 'My garden',
  timezone: 'UTC',
  defaultCurrency: 'USD',
  settingsRevision: 1,
  location: null,
};

describe('SettingsPage', () => {
  let params: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  const open = (tab: string) => params.next(convertToParamMap({ tab }));

  beforeEach(() => {
    localStorage.clear();
    params = new BehaviorSubject(convertToParamMap({ tab: 'garden' }));
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: () => {},
      removeEventListener: () => {},
      removeListener: () => {},
      addListener: () => {},
    }));
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(JSON.stringify({ data: { session: { authenticated: true, workspace } } }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
      ),
    );
    TestBed.configureTestingModule({
      providers: [
        provideRouter([{ path: '**', children: [] }]),
        { provide: ActivatedRoute, useValue: { paramMap: params, snapshot: {} } },
        {
          provide: AccountsClient,
          useValue: { request: vi.fn().mockResolvedValue({ people: [], invites: [] }) },
        },
      ],
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  async function render() {
    const fixture = TestBed.createComponent(SettingsPage);
    fixture.detectChanges();
    await new Promise((done) => setTimeout(done));
    fixture.detectChanges();
    return { fixture, root: fixture.nativeElement as HTMLElement };
  }
  const tabs = (root: HTMLElement) =>
    [...root.querySelectorAll('nav a')].map((a) => a.textContent!.trim());

  it('shows the garden and says what a missing location costs', async () => {
    signInAs(OWNER);
    const { fixture, root } = await render();
    await vi.waitFor(() => {
      fixture.detectChanges();
      expect(root.textContent).toContain('My garden');
    });
    expect(root.textContent).toContain('USD');
    expect(root.textContent).toContain('Location not set · UTC');
    expect(root.textContent).toContain('Edit garden');
  });

  it('offers setup only to the garden’s admins, whatever the address says', async () => {
    signInAs(OWNER);
    expect(tabs((await render()).root)).toEqual([
      'Garden',
      'Garden watch',
      'People',
      'Integrations',
      'Appearance',
      'Account',
      'Your data',
    ]);
    signInAs(MEMBER);
    open('integrations');
    const { root } = await render();
    expect(tabs(root)).toEqual(['Garden', 'People', 'Appearance', 'Account', 'Your data']);
    expect(root.querySelector('ai-connection-status')).toBeNull();
    expect(root.querySelector('garden-details')).not.toBeNull();
    expect(root.textContent).not.toContain('Edit garden');
  });

  it('keeps only the theme you chose, and forgets it for System', async () => {
    signInAs(MEMBER);
    open('appearance');
    const { fixture, root } = await render();
    const choose = (value: string) => {
      const radio = root.querySelector<HTMLInputElement>(`input[value=${value}]`)!;
      radio.checked = true;
      radio.dispatchEvent(new Event('change'));
      fixture.detectChanges();
    };
    choose('dark');
    expect(TestBed.inject(UiTheme).theme()).toBe('dark');
    expect({ ...localStorage }).toEqual({ 'canopy-theme': 'dark' });
    choose('system');
    expect(localStorage.length).toBe(0);
    expect(TestBed.inject(UiTheme).choice()).toBe('system');
  });

  it('sends addresses from before the sections had pages to the right one', () => {
    const go = (fragment: string | null, queryParams = {}) =>
      TestBed.inject(Router).serializeUrl(
        TestBed.runInInjectionContext(() =>
          settingsHome({ fragment, queryParams } as never),
        ) as never,
      );
    expect(go('soil-sensors')).toBe('/settings/integrations');
    expect(go('ai')).toBe('/settings/integrations');
    expect(go(null)).toBe('/settings/garden');
    expect(go(null, { oidc: 'linked' })).toBe('/settings/account?oidc=linked');
  });
});
