import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { expect, it } from 'vitest';
import { UiReveal } from './reveal';

@Component({
  imports: [UiReveal],
  template: `<label for="p">{{ name() }}<input id="p" type="password" value="secret" /></label>`,
})
class Host {
  readonly name = signal('First password');
}

it('shows and hides what was typed, and keeps the field named by its label', () => {
  const fixture = TestBed.createComponent(Host);
  fixture.detectChanges();
  const root = fixture.nativeElement as HTMLElement;
  document.body.append(root);
  const field = root.querySelector('input')!;
  const button = root.querySelector('button')!;
  expect(field.getAttribute('aria-label')).toBe('First password');
  expect(field.type).toBe('password');
  button.click();
  expect(field.type).toBe('text');
  expect(field.value).toBe('secret');
  expect(button.textContent).toBe('Hide');
  button.click();
  expect(field.type).toBe('password');
  fixture.componentInstance.name.set('New password');
  fixture.detectChanges();
  expect(field.getAttribute('aria-label')).toBe('New password');
});
