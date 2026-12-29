import { TestBed } from '@angular/core/testing';
import { beforeEach, describe, expect, it } from 'vitest';
import { UiTrendChart } from './trend-chart';

describe('UiTrendChart', () => {
  const at = (h: number) => new Date(Date.UTC(2026, 6, 1, h)).toISOString();
  beforeEach(() => TestBed.configureTestingModule({}));
  function render(points: { at: string; value: number }[]) {
    const f = TestBed.createComponent(UiTrendChart);
    f.componentRef.setInput('points', points);
    f.componentRef.setInput('label', 'Soil moisture');
    f.componentRef.setInput('low', 30);
    f.componentRef.setInput('high', 60);
    f.detectChanges();
    return f;
  }
  it('waits for enough readings', () => {
    expect(render([{ at: at(1), value: 40 }]).nativeElement.querySelector('svg')).toBeNull();
  });
  it('breaks the line across a gap instead of drawing through it', () => {
    const f = render([
      { at: at(0), value: 40 },
      { at: at(1), value: 39 },
      { at: at(9), value: 30 },
      { at: at(10), value: 29 },
    ]);
    expect(f.nativeElement.querySelector('.line').getAttribute('d').match(/M/g)).toHaveLength(2);
  });
  it('reads values from the keyboard and offers the same data as a table', () => {
    const f = render([
      { at: at(12), value: 40 },
      { at: at(13), value: 20 },
    ]);
    const svg = f.nativeElement.querySelector('svg') as SVGElement;
    expect(svg.getAttribute('aria-label')).toContain('Now 20%, between 20% and 40%');
    svg.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home' }));
    f.detectChanges();
    expect(f.nativeElement.querySelector('.readout').textContent).toContain('40%');
    expect(f.nativeElement.querySelector('tbody').textContent).toContain('20%');
  });
});
