import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ResolveDialog } from './FeedbackDetail';
import * as api from '../../../publication/api';
import type { FeedbackItemDetail } from '../../../publication/api';

vi.mock('../../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../../publication/api', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/api')>()),
    resolveFeedback: vi.fn(),
}));

const related = (n: number) => Array.from({ length: n }, (_, i) => `a:${i}`);

// Oracle: POST …/feedback/resolve takes at most MAX_RESOLVE_ITEMS ids
// (API.md); the dialog's default — the item and every related one — must
// stay within it however many related items there are.
describe('resolving with the related items', () => {
    it.each([0, 1, 199, 200, 250])('sends at most the API limit with %i related items', (n) => {
        const ids = api.resolveIds({ id: 'a:x', relatedOpen: related(n) }, true);
        expect(ids.length).toBe(Math.min(n + 1, api.MAX_RESOLVE_ITEMS));
        expect(ids[0]).toBe('a:x');
    });

    it('the default submit of a large group is accepted by the API limit', async () => {
        vi.mocked(api.resolveFeedback).mockResolvedValue({ resolved: api.MAX_RESOLVE_ITEMS });
        const item = { id: 'a:x', kind: 'answer', relatedOpen: related(250) } as unknown as FeedbackItemDetail;
        render(<ResolveDialog kbId="kb1" item={item} onClose={() => {}} onDone={() => {}} />);
        fireEvent.click(screen.getByRole('button', { name: 'fbResolveSubmitMany' }));
        await waitFor(() => expect(api.resolveFeedback).toHaveBeenCalled());
        const body = vi.mocked(api.resolveFeedback).mock.calls[0][1];
        expect(body.itemIds).toHaveLength(api.MAX_RESOLVE_ITEMS);
    });
});
