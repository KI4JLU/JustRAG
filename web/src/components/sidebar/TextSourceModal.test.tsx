import { describe, it, expect, vi, afterEach } from 'vitest';
import { render, renderHook, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import axios, { AxiosError } from 'axios';
import type { KnowledgeBase } from '../../types';
import { useFileManagement } from '../../hooks/useFileManagement';
import { useLibraryFiles } from '../../hooks/useLibraryFiles';
import { translations } from '../../i18n/translations';
import { TextSourceModal, TextSourceViewer } from './TextSourceModal';

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => (key.startsWith('textDuplicate') || key === 'errorAlreadyInKb') ? translations[key as keyof typeof translations].en : key, language: 'de' }),
}));

vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn() }) }));
vi.mock('../../contexts/KbCoreContext', () => ({
  useKbCore: () => ({ kbMgmt: { kbs: [{ id: 'other', name: 'History' }], globalKbs: [] } }),
}));

vi.mock('../../contexts/AuthContext', () => ({
  useOptionalSiteConfigs: () => ({ confluence_base_url: 'https://confluence.example.com/confluence' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));

// The editor is a Tiptap surface the jsdom suite cannot drive (and the pinned
// DS release predates it); a textarea stands in with the same value contract.
vi.mock('@ki4jlu/design-system', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@ki4jlu/design-system')>()),
  RichTextEditor: ({ value, onChange, 'aria-label': label, 'aria-invalid': invalid, 'aria-describedby': describedBy }: {
    value: string; onChange: (md: string) => void; 'aria-label'?: string; 'aria-invalid'?: boolean; 'aria-describedby'?: string;
  }) => (
    <textarea aria-label={label} aria-invalid={invalid} aria-describedby={describedBy} value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

function Harness({ onAdd, title = '', content = '' }: { onAdd: () => void; title?: string; content?: string }) {
  const [tv, setTv] = useState(title);
  const [cv, setCv] = useState(content);
  return (
    <TextSourceModal
      show onClose={() => {}} onTextSourceAdd={async () => { onAdd(); return 'added'; }}
      textSourceTitle={tv} setTextSourceTitle={setTv}
      textSourceContent={cv} setTextSourceContent={setCv}
    />
  );
}

// Oracle: `AddTextSource` in go-backend/internal/files/http_ingest.go answers a
// blank (whitespace-only) title or content with 400 — the dialog must refuse
// the same input before it closes, not after.
describe('TextSourceModal — required fields', () => {
  it('warns about a missing title and does not submit', async () => {
    const onAdd = vi.fn();
    render(<Harness onAdd={onAdd} content="Some body" />);
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));

    expect(screen.getByRole('alert')).toHaveTextContent('textTitleRequired');
    expect(screen.getByRole('alert')).not.toHaveTextContent('textContentRequired');
    const title = screen.getByRole('textbox', { name: 'textTitle' });
    expect(title).toHaveAttribute('aria-invalid', 'true');
    expect(title).toHaveAccessibleDescription('textTitleRequired');
    expect(onAdd).not.toHaveBeenCalled();
  });

  it('treats a whitespace-only title as missing', async () => {
    const onAdd = vi.fn();
    render(<Harness onAdd={onAdd} title="   " content="Some body" />);
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    expect(screen.getByRole('alert')).toHaveTextContent('textTitleRequired');
    expect(onAdd).not.toHaveBeenCalled();
  });

  it('names both fields when both are empty', async () => {
    render(<Harness onAdd={vi.fn()} />);
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    expect(screen.getByRole('alert')).toHaveTextContent('textTitleRequired · textContentRequired');
    expect(screen.getByRole('textbox', { name: 'textContent' })).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('textbox', { name: 'textContent' })).toHaveAccessibleDescription('textTitleRequired · textContentRequired');
  });

  it('clears the title warning on typing and submits once both are filled', async () => {
    const onAdd = vi.fn();
    render(<Harness onAdd={onAdd} content="Some body" />);
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'textTitle' }), 'Notes');

    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'textTitle' })).not.toHaveAttribute('aria-invalid');
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    expect(onAdd).toHaveBeenCalledTimes(1);
  });
});

describe('TextSourceViewer origin link', () => {
  const viewer = (origin: string | undefined, url: string) => render(
    <TextSourceViewer show onClose={() => {}} fileName="p.md" format="markdown" canDownload={false} origin={origin} content={`# Tetris\n\nSource: ${url}\n\nBody`} />,
  );

  it('labels a Wikipedia page "open original", not Confluence', () => {
    viewer('crawl', 'https://en.wikipedia.org/wiki/Tetris');
    expect(screen.getByRole('link', { name: 'openOriginal' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'openInConfluence' })).not.toBeInTheDocument();
  });

  it('does so without an origin too, and names a link under the Confluence base URL', () => {
    const { unmount } = viewer(undefined, 'https://en.wikipedia.org/wiki/Tetris');
    expect(screen.getByRole('link', { name: 'openOriginal' })).toBeInTheDocument();
    unmount();
    viewer(undefined, 'https://confluence.example.com/confluence/display/A/B');
    expect(screen.getByRole('link', { name: 'openInConfluence' })).toBeInTheDocument();
  });

  it('lets a crawl origin win over a link under the Confluence base URL', () => {
    viewer('crawl', 'https://confluence.example.com/confluence/display/A/B');
    expect(screen.getByRole('link', { name: 'openOriginal' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'openInConfluence' })).not.toBeInTheDocument();
  });

  it('names Confluence for a Confluence file', () => {
    viewer('confluence', 'https://elsewhere.example.org/x');
    expect(screen.getByRole('link', { name: 'openInConfluence' })).toBeInTheDocument();
  });
});

const kb = { id: 'topic' } as KnowledgeBase;

function AddTextFlow() {
  const fileMgmt = useFileManagement({ currentKb: kb });
  const [open, setOpen] = useState(true);
  return (<>
    {open && <TextSourceModal
      show onClose={() => setOpen(false)} onTextSourceAdd={fileMgmt.handleTextSourceAdd}
      textSourceTitle={fileMgmt.textSourceTitle} setTextSourceTitle={fileMgmt.setTextSourceTitle}
      textSourceContent={fileMgmt.textSourceContent} setTextSourceContent={fileMgmt.setTextSourceContent}
    />}
    <ul aria-label="Sources">{fileMgmt.files.map(file => <li key={file.id}>{file.name}</li>)}</ul>
  </>);
}

describe('adding duplicate text', () => {
  afterEach(() => vi.restoreAllMocks());

  async function submitDuplicate(kbId = 'other') {
    const file = {
      id: 'library', name: 'Original.md', createdAt: '2026-10-26T12:00:00Z',
      kbs: [{ kbId, fileId: 'copy', status: 'completed' }],
    };
    const refusal = Object.assign(new AxiosError(), { response: { status: 409, data: { code: 'duplicate_content', file } } });
    const post = vi.spyOn(axios, 'post').mockRejectedValueOnce(refusal);
    render(<AddTextFlow />);
    await userEvent.type(screen.getByRole('textbox', { name: 'textTitle' }), 'New');
    await userEvent.type(screen.getByRole('textbox', { name: 'textContent' }), 'The text');
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    await screen.findByText(/Used in: History/);
    expect(screen.getByRole('dialog', { name: 'Text already exists' })).toHaveAccessibleDescription(
      'This text already exists in your files as “Original.md” (added 26.10.2026). Used in: History.',
    );
    expect(post).toHaveBeenNthCalledWith(1, expect.stringMatching(/\/api\/kb\/topic\/text$/), { title: 'New.md', content: 'The text' });
    return post;
  }

  it.each([
    ['Use the existing file', 'use_existing'],
    ['Add as a new file', 'create_new'],
  ])('repeats the request for “%s” and refreshes the lists', async (action, choice) => {
    const post = await submitDuplicate();
    post.mockResolvedValueOnce({ data: { id: 'new-copy' } });
    const original = { id: 'library', name: 'Original.md', kbs: [] };
    const links = [{ kbId: 'topic', fileId: 'new-copy', status: 'completed' }];
    const after = choice === 'use_existing'
      ? [{ ...original, kbs: links }]
      : [original, { id: 'independent', name: 'New.md', kbs: links }];
    let libraryReads = 0;
    const fetched = vi.spyOn(axios, 'get').mockImplementation(async (url) => {
      if (url.endsWith('/api/library/files')) {
        const items = ++libraryReads === 1 ? [original] : after;
        return { data: { items, total: items.length } };
      }
      if (url.includes('/api/kb/topic/files?')) return { data: [{ id: 'new-copy', name: 'New.md', status: 'completed' }] };
      return { data: { items: [] } };
    });
    const library = renderHook(() => useLibraryFiles({ withSources: true }));
    await waitFor(() => expect(library.result.current.status).toBe('ready'));
    expect(library.result.current.files).toEqual([original]);
    await userEvent.click(screen.getByRole('button', { name: action }));
    expect(post).toHaveBeenNthCalledWith(2, expect.stringMatching(/\/api\/kb\/topic\/text$/), {
      title: 'New.md', content: 'The text', onDuplicate: choice, duplicateOf: 'library',
    });
    expect(fetched).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/topic\/files\?limit=10000$/), expect.anything());
    expect(screen.getByRole('list', { name: 'Sources' })).toHaveTextContent('New.md');
    await waitFor(() => expect(library.result.current.files).toEqual(after));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('returns to the filled draft when the offered file disappeared', async () => {
    const post = await submitDuplicate();
    post.mockRejectedValueOnce(Object.assign(new AxiosError(), { response: { status: 409, data: { code: 'duplicate_file_unavailable' } } }));
    await userEvent.click(screen.getByRole('button', { name: 'Use the existing file' }));
    expect(screen.queryByRole('dialog', { name: 'Text already exists' })).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'textTitle' })).toHaveValue('New');
    expect(screen.getByRole('textbox', { name: 'textContent' })).toHaveValue('The text');
    expect(toast.error).toHaveBeenLastCalledWith(translations.textDuplicateUnavailable.en);
    expect(post).toHaveBeenCalledTimes(2);

    post.mockResolvedValueOnce({ data: { id: 'fresh' } });
    vi.spyOn(axios, 'get').mockResolvedValueOnce({ data: [] });
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    expect(post).toHaveBeenNthCalledWith(3, expect.stringMatching(/\/api\/kb\/topic\/text$/), { title: 'New.md', content: 'The text' });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('closes the dialog and shows the source added in another tab', async () => {
    const post = await submitDuplicate();
    post.mockRejectedValueOnce(Object.assign(new AxiosError(), { response: { status: 409, data: { code: 'already_in_kb', fileId: 'other-copy' } } }));
    const fetched = vi.spyOn(axios, 'get').mockResolvedValueOnce({ data: [{ id: 'other-copy', name: 'Other tab.md', status: 'completed' }] });
    await userEvent.click(screen.getByRole('button', { name: 'Add as a new file' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(fetched).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/topic\/files\?limit=10000$/), expect.anything());
    expect(screen.getByRole('list', { name: 'Sources' })).toHaveTextContent('Other tab.md');
    expect(toast.error).toHaveBeenLastCalledWith('“New.md” is already in this topic.');
  });

  it('shows a linked topic outside the overview', async () => {
    const usage = vi.spyOn(axios, 'get').mockResolvedValueOnce({ data: { kbs: [{ id: 'unsubscribed', name: 'History' }] } });
    await submitDuplicate('unsubscribed');
    expect(usage).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/library\/usage$/));
  });

  it('counts a linked topic whose name cannot be read instead of showing its ID', async () => {
    vi.spyOn(axios, 'get').mockRejectedValueOnce(new Error('usage read failed'));
    const file = {
      id: 'library', name: 'Original.md', createdAt: '2026-10-26T12:00:00Z',
      kbs: [{ kbId: 'other', fileId: 'a', status: 'completed' }, { kbId: 'hidden-topic-id', fileId: 'b', status: 'completed' }],
    };
    vi.spyOn(axios, 'post').mockRejectedValueOnce(Object.assign(new AxiosError(), { response: { status: 409, data: { code: 'duplicate_content', file } } }));
    render(<AddTextFlow />);
    await userEvent.type(screen.getByRole('textbox', { name: 'textTitle' }), 'New');
    await userEvent.type(screen.getByRole('textbox', { name: 'textContent' }), 'The text');
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    const dialog = await screen.findByRole('dialog', { name: 'Text already exists' });
    await waitFor(() => expect(dialog).toHaveAccessibleDescription(
      'This text already exists in your files as “Original.md” (added 26.10.2026). Used in: History, 1 more.',
    ));
    expect(dialog).not.toHaveTextContent('hidden-topic-id');
  });

  it('closes on a first submit whose text is already in the topic', async () => {
    vi.spyOn(axios, 'post').mockRejectedValueOnce(Object.assign(new AxiosError(), { response: { status: 409, data: { code: 'already_in_kb', fileId: 'copy' } } }));
    vi.spyOn(axios, 'get').mockResolvedValueOnce({ data: [{ id: 'copy', name: 'Earlier.md', status: 'completed' }] });
    render(<AddTextFlow />);
    await userEvent.type(screen.getByRole('textbox', { name: 'textTitle' }), 'New');
    await userEvent.type(screen.getByRole('textbox', { name: 'textContent' }), 'The text');
    await userEvent.click(screen.getByRole('button', { name: 'addTextSource' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(screen.getByRole('list', { name: 'Sources' })).toHaveTextContent('Earlier.md');
  });

  it('returns to the filled form on cancel', async () => {
    const post = await submitDuplicate();
    await userEvent.click(screen.getByRole('button', { name: 'cancel' }));
    expect(screen.getByRole('textbox', { name: 'textTitle' })).toHaveValue('New');
    expect(screen.getByRole('textbox', { name: 'textContent' })).toHaveValue('The text');
    expect(post).toHaveBeenCalledTimes(1);
  });
});
