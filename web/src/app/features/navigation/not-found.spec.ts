import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { describe, expect, it } from 'vitest';
import { routes } from '../../app.routes';
import { NotFoundPage } from './not-found';

describe('unknown addresses', () => {
  it('names the problem and links back to Today', async () => {
    TestBed.configureTestingModule({
      providers: [provideRouter([{ path: '**', component: NotFoundPage }])],
    });
    const h = await RouterTestingHarness.create('/no/such/page');
    const el = h.routeNativeElement!;
    expect(el.querySelector('h1')?.textContent).toBe('Page not found');
    expect(el.querySelector('a')?.getAttribute('href')).toBe('/');
    expect(TestBed.inject(Router).url).toBe('/no/such/page');
  });

  it('is the last child of the signed-in shell, and nothing sits behind it', () => {
    const shell = routes.at(-1)!;
    expect(shell.path).toBe('');
    expect(shell.canActivate).toHaveLength(1);
    expect(shell.children!.at(-1)!.path).toBe('**');
    expect(routes.some((r) => r.path === 'release')).toBe(true);
  });
});
