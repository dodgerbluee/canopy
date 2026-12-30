import { SERVER_ERROR, type GqlResult } from './client';

/**
 * What to tell someone when a change came back without an answer. The server
 * reports its own failures as a normal response with `errors` and no payload,
 * which must never read as saved. A refusal (`problems`) is an answer. Empty
 * when there is one, and for the kinds a caller already handles.
 */
export function unanswered(res: GqlResult<unknown>, field: string): string {
  if (res.kind !== 'ok') return '';
  const payload = (res.data as Record<string, unknown> | null)?.[field];
  return payload && !res.errors?.length ? '' : SERVER_ERROR;
}
