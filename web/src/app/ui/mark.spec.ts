import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { UiMark } from './mark';

describe('UiMark', () => {
  it('draws the assistant mark at the asked size and hides it from screen readers', () => {
    const fixture = TestBed.createComponent(UiMark);
    fixture.componentRef.setInput('size', 40);
    fixture.detectChanges();
    const svg = (fixture.nativeElement as HTMLElement).querySelector('svg');
    expect(svg?.getAttribute('width')).toBe('40');
    expect(svg?.getAttribute('height')).toBe('40');
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(svg?.querySelector('.sprout')).toBeTruthy();
    expect(svg?.querySelector('.hand')).toBeTruthy();
  });
});
