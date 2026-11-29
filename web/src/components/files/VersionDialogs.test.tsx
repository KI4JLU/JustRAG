import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider as DesignSystemThemeProvider } from '@ki4jlu/design-system';
import axios from 'axios';
import { VersionDialogs } from './VersionDialogs';
import { closeReplace, dismissOffer, offerVersion, openReplace, useVersionDialogs } from './versionStore';
import { translations } from '../../i18n/translations';
import { ToastProvider } from '../../contexts/ToastContext';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({ language: 'en', t: (k: string) => translations[k as keyof typeof translations]?.en ?? k }),
}));

function Harness() {
    useVersionDialogs();
    return <VersionDialogs />;
}

function renderHost() {
    render(<DesignSystemThemeProvider><ToastProvider><Harness /></ToastProvider></DesignSystemThemeProvider>);
}

const OLD = { id: 'old-1', name: 'Haushalt_2025.xlsx', createdAt: '2026-01-01T00:00:00Z' };

beforeEach(() => {
    vi.clearAllMocks();
    Element.prototype.scrollIntoView = vi.fn();
    // Empty the module-level queue a previous test may have left (extra dismisses are no-ops).
    act(() => { for (let i = 0; i < 10; i++) dismissOffer(); closeReplace(); });
    mockedAxios.post.mockResolvedValue({ data: { relinked: [{ kbId: 'kb1', done: false }], skipped: [], deleteOldScheduled: false } });
    mockedAxios.get.mockResolvedValue({ data: { items: [
        { id: 'old-1', name: 'Haushalt_2025.xlsx', mime: 'x', size: 1, createdAt: '2026-01-01T00:00:00Z', kbs: [] },
        { id: 'new-1', name: 'Haushalt_2026.xlsx', mime: 'x', size: 1, createdAt: '2026-11-01T00:00:00Z', kbs: [] },
    ], total: 2 } });
});

// Oracle: the #242 upload suggestion — default keep both (no request);
// „Replaces this file" relinks the candidate to the new upload.
describe('VersionDialogs', () => {
    it('keeps both files by default', async () => {
        renderHost();
        act(() => offerVersion({ newFile: { id: 'new-1', name: 'Haushalt_2026.xlsx' }, candidates: [OLD] }));
        await userEvent.click(await screen.findByRole('button', { name: 'Keep as a separate file' }));
        expect(mockedAxios.post).not.toHaveBeenCalled();
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    });

    it('replaces the candidate with the new upload', async () => {
        renderHost();
        act(() => offerVersion({ newFile: { id: 'new-1', name: 'Haushalt_2026.xlsx' }, candidates: [OLD] }));
        await userEvent.click(await screen.findByRole('button', { name: 'Replaces this file' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/old-1\/replace$/), { withId: 'new-1', deleteOld: false },
        ));
    });

    it('replaces a file with a chosen newer version, deleting the old one on request', async () => {
        renderHost();
        act(() => openReplace({ oldFile: { id: 'old-1', name: 'Haushalt_2025.xlsx' } }));
        await userEvent.click(await screen.findByText('Haushalt_2026.xlsx'));
        await userEvent.click(screen.getByRole('checkbox', { name: 'Delete "Haushalt_2025.xlsx" afterwards' }));
        await userEvent.click(screen.getByRole('button', { name: 'Replace' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/old-1\/replace$/), { withId: 'new-1', deleteOld: true },
        ));
    });
});
