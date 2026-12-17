import { afterEach, expect, it, vi } from 'vitest';
import { authFetch } from '../api';
import { setKbPreview } from '../preview/kbPreview';
import { postAgentTurn } from './agent';

vi.mock('../api', () => ({ authFetch: vi.fn(), API_BASE_URL: '' }));
afterEach(() => setKbPreview(null));

it.each([
  ['topic', undefined, 'view'],
  [undefined, 'topic', 'view'],
  ['other', undefined, null],
  [undefined, undefined, null],
] as const)('uses the preview for selected %s or bound %s', (selected, bound, header) => {
  setKbPreview({ kbId: 'topic', role: 'view', ownRole: 'owner' });
  postAgentTurn('atlas', 'key', new AbortController().signal, {
    messages: [], forwardedProps: { language: 'de', kbId: selected },
    ...(bound && { threadId: 'chat', resume: [{ interruptId: 'i', status: 'resolved' }] }),
  }, bound);
  expect(new Headers(vi.mocked(authFetch).mock.lastCall?.[1]?.headers).get('X-KB-Preview-Role')).toBe(header);
});
