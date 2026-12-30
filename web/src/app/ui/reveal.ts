import { type AfterViewChecked, Directive, ElementRef, inject, type OnInit } from '@angular/core';

/** Puts a Show button on a password field, so a typed secret can be checked. */
@Directive({ selector: 'input[type=password]' })
export class UiReveal implements OnInit, AfterViewChecked {
  private readonly field = inject<ElementRef<HTMLInputElement>>(ElementRef).nativeElement;
  private readonly wrap = document.createElement('span');
  private readonly button = document.createElement('button');

  ngOnInit(): void {
    const { field, wrap, button } = this;
    wrap.className = 'reveal';
    button.type = 'button';
    button.addEventListener('click', () => this.show(field.type === 'password'));
    field.form?.addEventListener('submit', () => this.show(false));
    this.show(false);
    field.replaceWith(wrap);
    wrap.append(field, button);
  }

  ngAfterViewChecked(): void {
    // The button would otherwise become part of the name its label gives.
    const name = [...(this.field.closest('label')?.childNodes ?? [])]
      .filter((n) => n !== this.wrap)
      .map((n) => n.textContent)
      .join(' ')
      .replace(/\s+/g, ' ')
      .trim();
    if (name && name !== this.field.getAttribute('aria-label'))
      this.field.setAttribute('aria-label', name);
    // A closed dialog keeps its form: never reopen it with a secret on show.
    if (!this.field.isConnected) this.show(false);
  }

  private show(on: boolean): void {
    this.field.type = on ? 'text' : 'password';
    this.button.textContent = on ? 'Hide' : 'Show';
    this.button.setAttribute('aria-label', on ? 'Hide what you typed' : 'Show what you typed');
  }
}
