import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider as DesignSystemThemeProvider } from '@ki4jlu/design-system';
import axios from 'axios';
import { LibrarySidePanel } from './LibrarySidePanel';
import { LIBRARY_DRAG_TYPE } from './libraryDrag';
import { translations } from '../../i18n/translations';
import { ToastProvider } from '../../contexts/ToastContext';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({
        language: 'en',
        t: (key: string) => translations[key as keyof typeof translations]?.en ?? key,
    }),
}));

const FILES = [
    { id: 'f1', name: 'Bericht.pdf', mime: 'application/pdf', size: 10, createdAt: '2026-11-28T09:00:00Z', kbs: [{ kbId: 'kb1', fileId: 'c1', status: 'completed' }] },
    { id: 'f2', name: 'Notizen.txt', mime: 'text/plain', size: 4, createdAt: '2026-11-27T09:00:00Z', kbs: [] },
];

function renderPanel(props: Partial<React.ComponentProps<typeof LibrarySidePanel>> = {}) {
    const onAttach = vi.fn();
    const onSourcesChanged = vi.fn();
    render(
        <DesignSystemThemeProvider>
            <ToastProvider>
                <LibrarySidePanel kbId="kb1" canAdd onAttach={onAttach} onSourcesChanged={onSourcesChanged} {...props} />
            </ToastProvider>
        </DesignSystemThemeProvider>,
    );
    return { onAttach, onSourcesChanged };
}

beforeEach(() => {
    vi.clearAllMocks();
    mockedAxios.get.mockImplementation(async (url: string) => {
        if (url.endsWith('/api/library/files')) return { data: { items: FILES, total: 2 } };
        if (url.endsWith('/api/library/folders')) return { data: { items: [] } };
        throw new Error(url);
    });
    mockedAxios.post.mockResolvedValue({ data: { added: [{ fileId: 'c2', userFileId: 'f2' }], skipped: [] } });
});

// Oracle: the #219 sidebar scope — a check mark on files already in the
// topic, a „+" keyboard alternative to the drag (only with addSources), and
// the drag carries the library file under its own type.
describe('LibrarySidePanel', () => {
    it('marks files that are already sources and offers „+" only for the others', async () => {
        renderPanel();
        await screen.findByText('Bericht.pdf');
        expect(screen.getByRole('img', { name: 'Already a source in this topic' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Add Bericht.pdf as a source' })).toBeNull();
        expect(screen.getByRole('button', { name: 'Add Notizen.txt as a source' })).toBeInTheDocument();
    });

    it('adds a file as a source with „+" and refreshes the topic', async () => {
        const { onSourcesChanged } = renderPanel();
        await userEvent.click(await screen.findByRole('button', { name: 'Add Notizen.txt as a source' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/kb\/kb1\/files\/from-library$/), { userFileIds: ['f2'] },
        ));
        expect(onSourcesChanged).toHaveBeenCalled();
    });

    it('offers no „+" without addSources, but still attaching', async () => {
        const { onAttach } = renderPanel({ canAdd: false });
        await screen.findByText('Notizen.txt');
        expect(screen.queryByRole('button', { name: 'Add Notizen.txt as a source' })).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'Attach Notizen.txt to the message' }));
        expect(onAttach).toHaveBeenCalledWith(expect.objectContaining({ id: 'f2' }));
    });

    it('drags a file under the library drag type', async () => {
        renderPanel();
        const row = (await screen.findByText('Notizen.txt')).closest('li')!;
        const data: Record<string, string> = {};
        fireEvent.dragStart(row, { dataTransfer: { setData: (k: string, v: string) => { data[k] = v; }, effectAllowed: 'none' } });
        expect(JSON.parse(data[LIBRARY_DRAG_TYPE])).toMatchObject({ id: 'f2', name: 'Notizen.txt' });
    });
});
