import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { UiAvatar } from './avatar';

function render(name: string, src = '') {
  const f = TestBed.createComponent(UiAvatar);
  f.componentRef.setInput('name', name);
  f.componentRef.setInput('src', src);
  f.detectChanges();
  return f.nativeElement as HTMLElement;
}

describe('UiAvatar', () => {
  it('shows a first letter on a color that stays the same for a name', () => {
    const a = render(' rosa');
    expect(a.dataset['letter']).toBe('R');
    expect(a.textContent?.trim()).toBe('');
    expect(a.style.background).toMatch(/^var\(--avatar-[a-z]+\)$/);
    expect(render(' rosa').style.background).toBe(a.style.background);
    expect(render('').dataset['letter']).toBe('?');
  });

  it('shows the photo instead when there is one, and stays out of the accessible name', () => {
    const el = render('Rosa', '/api/auth/avatars/1?v=2');
    expect(el.querySelector('img')?.getAttribute('src')).toBe('/api/auth/avatars/1?v=2');
    expect(el.textContent?.trim()).toBe('');
    expect(el.getAttribute('aria-hidden')).toBe('true');
  });
});
