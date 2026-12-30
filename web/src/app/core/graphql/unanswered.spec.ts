import { expect, it } from 'vitest';
import { unanswered } from './unanswered';

it('takes only a payload without errors as an answer', () => {
  const failed = [{ message: 'internal' }];
  expect(unanswered({ kind: 'ok', data: { save: { problems: [] } }, errors: [] }, 'save')).toBe('');
  expect(unanswered({ kind: 'ok', data: null, errors: failed }, 'save')).toContain(
    'may not have worked',
  );
  expect(unanswered({ kind: 'ok', data: { save: null }, errors: [] }, 'save')).not.toBe('');
  expect(unanswered({ kind: 'ok', data: { save: {} }, errors: failed }, 'save')).not.toBe('');
  expect(unanswered({ kind: 'network' }, 'save')).toBe('');
});
