import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import axios from 'axios';
import { beforeEach, expect, it, vi } from 'vitest';
import { AppShellLayout } from '@ki4jlu/design-system';
import { ChatContentPanel } from './ChatContentPanel';
import { AgentFiles } from './AgentFiles';
import { translations } from '../../i18n/translations';
import { stubViewport } from '../../test/viewport';
import type { Message } from '../../types';
import { triggerDownload } from '../../utils/exportAnswer';

vi.mock('axios');
vi.mock('../../utils/exportAnswer', () => ({ triggerDownload: vi.fn() }));
const de = (key: string) => translations[key as keyof typeof translations]?.de ?? key;
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: de, language: 'de' }) }));
const toast = { error: vi.fn(), info: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));

const report = { userFileId: 'r', name: 'Wärme im Altbau.md', mime: 'text/markdown', size: 15176 };
const data = { userFileId: 'd', name: 'werte.csv', mime: 'text/csv', size: 18 };
const archive = { userFileId: 'z', name: 'alles.zip', mime: 'application/zip', size: 900 };
const show = (transcriptKey = 1) => <AppShellLayout logo={<span />} nav={<span />} leftOpen onLeftOpenChange={() => {}} mobileTabs={[]} activeMobileTab="" onMobileTabChange={() => {}}><ChatContentPanel messages={[]} transcriptKey={transcriptKey} filesPanel={null} seeCitations={false} sourceProps={{ canPreview: false, canDownload: false }}>
    <AgentFiles files={[report, data, archive]} inline />
</ChatContentPanel></AppShellLayout>;

beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
        if (url.endsWith('/r/download')) return { data: config?.responseType === 'blob' ? new Blob(['x']) : '# Bericht\n\nEin **Fakt** ([Quelle](https://example.org/a)).\n\n![x](https://tracker.example/p.png)' };
        if (url.endsWith('/d/text')) return { data: { text: 'a | b', markdown: false } };
        throw new Error('gone');
    });
});

it('shows type and size, and reads a report in the side panel', async () => {
    const { container, rerender } = render(show());
    expect(screen.getByText('Dokument · MD · 14,8 KB')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: report.name }));
    const panel = await screen.findByRole('region', { name: report.name });
    expect(await within(panel).findByRole('heading', { name: 'Bericht' })).toBeVisible();
    expect(within(panel).getByRole('link', { name: 'Quelle' })).toHaveAttribute('href', 'https://example.org/a');
    expect(container.querySelector('img[src*="tracker"]'), 'a file loads nothing from elsewhere').toBeNull();
    fireEvent.click(screen.getByRole('button', { name: data.name }));
    expect(await screen.findByText('a | b')).toBeVisible();
    // Another chat: the file belongs to the old one.
    rerender(show(2));
    expect(screen.queryByText('a | b')).toBeNull();
});

it('downloads from the card without opening it, and offers no reading of a file it cannot show', async () => {
    render(show());
    fireEvent.click(screen.getByRole('button', { name: `${report.name} herunterladen` }));
    await waitFor(() => expect(triggerDownload).toHaveBeenCalledWith(expect.any(Blob), report.name));
    expect(screen.queryByRole('region', { name: report.name })).toBeNull();
    expect(screen.queryByRole('button', { name: archive.name })).toBeNull();
    expect(screen.getByRole('button', { name: `${archive.name} herunterladen` })).toBeVisible();
});

it('says so when the file is gone', async () => {
    vi.mocked(axios.get).mockRejectedValue(new Error('404'));
    render(show());
    fireEvent.click(screen.getByRole('button', { name: report.name }));
    expect(await screen.findByText(de('previewLoadError'))).toBeVisible();
});

it('opens the file an answer hands over, but none of a loaded chat and none over the chat on a phone', async () => {
    const question = { role: 'user' as const, content: 'Recherchiere' };
    const answer = { role: 'ai' as const, content: 'Fertig.', attachments: [archive, report] };
    const chat = (messages: Message[], answering: boolean, transcriptKey = 1) => <AppShellLayout logo={<span />} nav={<span />} leftOpen onLeftOpenChange={() => {}} mobileTabs={[]} activeMobileTab="" onMobileTabChange={() => {}}>
        <ChatContentPanel messages={messages} answering={answering} transcriptKey={transcriptKey} filesPanel={null} seeCitations={false} sourceProps={{ canPreview: false, canDownload: false }}><p>chat</p></ChatContentPanel>
    </AppShellLayout>;
    const opened = () => screen.queryByRole('region', { name: report.name });
    const { rerender } = render(chat([], false));
    rerender(chat([question, answer], false));
    expect(opened(), 'a loaded chat').toBeNull();
    // The next answer starts; the old file is no news, the new one is.
    rerender(chat([question, answer, question], true));
    rerender(chat([question, answer, question, { role: 'ai', content: '', attachments: undefined }], true));
    expect(opened()).toBeNull();
    const next = { ...answer, attachments: [{ ...report, userFileId: 'r', name: 'Neu.md' }] };
    rerender(chat([question, answer, question, next], true));
    expect(await screen.findByRole('region', { name: 'Neu.md' })).toBeVisible();
    // Closed stays closed when the answer settles.
    fireEvent.click(screen.getByRole('button', { name: de('sidePanelCloseFile') }));
    rerender(chat([question, answer, question, { ...next, attachments: [...next.attachments] }], false));
    expect(screen.queryByRole('region', { name: 'Neu.md' })).toBeNull();

    stubViewport(false);
    rerender(chat([question], true, 2));
    rerender(chat([question, answer], true, 2));
    expect(opened(), 'a phone').toBeNull();
});
