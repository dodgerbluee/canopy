import { readFileSync } from 'node:fs';
import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, Routes, provideRouter } from '@angular/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { OWNER, signInAs } from '../core/auth/testing';
import { SessionService } from '../core/auth/session';
import { UiTheme } from '../ui/theme';
import { GardenAssistant } from '../features/assistant/garden-assistant';
import { AppShell, sectionFor } from './shell';

// jsdom has no matchMedia; UiTheme reads the system preference at construction.
function stubMatchMedia(matches = false): void {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
}

@Component({ standalone: true, template: '' })
class BlankComponent {}

// The shell decides what is reachable, so the spec needs the routes to exist.
const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'today' },
  { path: 'today', component: BlankComponent },
  { path: 'plants', component: BlankComponent },
  { path: 'rounds', component: BlankComponent },
  { path: 'calendar', component: BlankComponent },
  { path: 'year', component: BlankComponent },
  { path: 'more', component: BlankComponent },
  { path: 'insights', component: BlankComponent },
  { path: 'journal', component: BlankComponent },
  { path: 'care', component: BlankComponent },
  { path: 'inbox', component: BlankComponent },
  { path: 'purchases', component: BlankComponent },
  { path: 'settings', component: BlankComponent },
  { path: 'login', component: BlankComponent },
];

describe('AppShell', () => {
  let session: SessionService;
  let router: Router;

  beforeEach(() => {
    stubMatchMedia();
    TestBed.configureTestingModule({ providers: [provideRouter(routes)] });
    router = TestBed.inject(Router);
    session = TestBed.inject(SessionService);
    session.state.set('authed');
    session.info.set({
      workspaceId: 'abcdef01-2345-6789-abcd-ef0123456789',
      expiresAt: '2026-11-02T00:00:00Z',
      csrfToken: 'c',
    });
  });

  function render() {
    const fixture = TestBed.createComponent(AppShell);
    fixture.detectChanges();
    return fixture;
  }

  it('renders desktop and mobile primary navigation with accessible names', () => {
    const root = render().nativeElement as HTMLElement;
    expect(root.querySelector('nav[aria-label="Primary"]')).toBeTruthy();
    expect(root.querySelector('nav[aria-label="Primary mobile"]')).toBeTruthy();
  });

  it('gives every nav item a visible accessible name, not only an icon', () => {
    const root = render().nativeElement as HTMLElement;
    const names = [...root.querySelectorAll('nav[aria-label="Primary"] a')].map((a) =>
      a.textContent?.replace(/\s+/g, ' ').trim(),
    );
    for (const name of names) expect(name).toBeTruthy();
    expect(names).toEqual([
      ...['Today', 'Plants', 'Garden', 'Rounds'],
      ...['This season', 'Scheduled care', 'New plantings', 'Calendar'],
      ...['Journal', 'AI reviews', 'Purchases', 'Inbox'],
    ]);
  });

  it('gives a phone the five main places, rounds in the middle, with everything else behind one link', () => {
    const root = render().nativeElement as HTMLElement;
    const hrefs = (selector: string) =>
      [...root.querySelectorAll(selector)].map((a) => a.getAttribute('href'));
    expect(hrefs('nav[aria-label="Primary mobile"] a')).toEqual([
      '/',
      '/plants',
      '/rounds',
      '/watch',
      '/year',
    ]);
    expect(hrefs('.top-more')).toEqual(['/more']);
  });

  it('keeps everything about you behind your name', async () => {
    const press = async () => {
      signInAs(OWNER);
      session.info.update((info) => ({ ...info!, version: '1.4.0' }));
      const f = render();
      const root = f.nativeElement as HTMLElement;
      const trigger = root.querySelector<HTMLButtonElement>('.nav-foot button')!;
      expect(trigger.getAttribute('aria-label')).toBe('Account menu for owner');
      expect(root.textContent).not.toContain('Sign out');
      trigger.click();
      await f.whenStable();
      f.detectChanges();
      return [...document.querySelectorAll('[role=menuitem]')].map((i) => i.textContent!.trim());
    };
    const items = await press();
    expect(items[0]).toMatch(/^(Light|Dark) mode$/);
    expect(items.slice(1)).toEqual(['Settings', 'Admin', 'Sign out', 'GitHub', '1.4.0']);
    const links = [...document.querySelectorAll('.release a')];
    expect(links.map((a) => [a.getAttribute('aria-label'), a.getAttribute('href')])).toEqual([
      ['Canopy on GitHub', 'https://github.com/dodgerbluee/canopy'],
      ['Version 1.4.0, release notes', 'https://github.com/dodgerbluee/canopy/releases'],
    ]);
    const key = (name: string) =>
      document.activeElement!.dispatchEvent(
        new KeyboardEvent('keydown', { key: name, bubbles: true }),
      );
    key('End');
    expect(document.activeElement).toBe(links[1]);
    key('ArrowUp');
    expect(document.activeElement).toBe(links[0]);
  });

  it('opens the assistant from one floating button, outside the menus', () => {
    const root = render().nativeElement as HTMLElement;
    const assistant = TestBed.inject(GardenAssistant);
    const buttons = [...root.querySelectorAll('button')].filter((b) =>
      b.textContent?.includes('Ask'),
    );
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(['Ask Canopy']);
    expect(buttons[0].closest('nav, aside')).toBeNull();
    buttons[0].click();
    expect(assistant.open()).toBe(true);
  });

  it('marks the current section current for assistive tech', async () => {
    const fixture = render();
    await router.navigate(['/care']);
    fixture.detectChanges();
    const current = (fixture.nativeElement as HTMLElement).querySelector(
      'nav[aria-label="Primary"] a[aria-current="page"]',
    );
    expect(current?.getAttribute('href')).toBe('/care');
    const short = (fixture.nativeElement as HTMLElement).querySelector(
      '.rail-short a[aria-current="page"]',
    );
    expect(short?.getAttribute('href')).toBe('/year'); // care is part of Plan
  });

  it('applies the stored theme at startup without a header theme control', () => {
    const theme = TestBed.inject(UiTheme);
    theme.set('dark');
    render();
    expect(document.documentElement.dataset['theme']).toBe('dark');
  });

  it('keeps decorative glyphs out of the accessible name', () => {
    const root = render().nativeElement as HTMLElement;
    const svgs = [...root.querySelectorAll('ui-icon svg')];
    expect(svgs.length).toBeGreaterThan(0);
    for (const svg of svgs) expect(svg.getAttribute('aria-hidden')).toBe('true');
  });

  it('draws the shell from design tokens only, with no inline colors', () => {
    // The shell is the reference surface for the new palette: a hardcoded hex here
    // is a color that no theme can change.
    for (const file of ['./shell.html', './shell.css']) {
      const source = readFileSync(new URL(file, import.meta.url), 'utf8');
      expect(source, `${file} hardcodes a color`).not.toMatch(/#[0-9a-fA-F]{3,8}\b|\brgba?\(/);
    }
  });
});

describe('sectionFor', () => {
  it('puts every address under one of the places in the menu', () => {
    for (const [url, section] of [
      ['/', 'today'],
      ['/?x=1#top', 'today'],
      ['/plants/plant-7/edit', 'plants'],
      ['/watch', 'garden'],
      ['/planning?plan=1', 'plan'],
      ['/calendar', 'plan'],
      ['/care/plan', 'plan'],
      ['/settings/integrations', 'settings'],
      ['/admin/users', 'settings'],
      ['/journal', 'more'],
      ['/rounds/plant-7', 'rounds'],
      ['/purchases/new', 'more'],
    ])
      expect(sectionFor(url), url).toBe(section);
  });
});
