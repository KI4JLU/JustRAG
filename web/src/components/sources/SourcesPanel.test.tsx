import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, it, expect, vi } from 'vitest';
import { SourcesPanel } from './SourcesPanel';
import { openSourceDetails } from '../../hooks/sourceDetails';

// The library drop toasts its result; the toast itself is not under test here.
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }) }));
vi.mock('../sidebar/SourcesGrid', () => ({ SourcesGrid: () => <div data-testid="sources-grid" /> }));
// The stub records its props so the manage gate handed to the list is visible.
let sectionProps: Record<string, unknown> = {};
vi.mock('../sidebar/SourcesSection', () => ({
  SourcesSection: (props: Record<string, unknown>) => { sectionProps = props; return <div data-testid="sources-section" />; },
}));
vi.mock('../sidebar/WebsiteModal', () => ({ WebsiteModal: () => null }));
vi.mock('../sidebar/RssModal', () => ({ RssModal: () => null }));
vi.mock('../sidebar/ConfluenceModal', () => ({ ConfluenceModal: () => null }));
vi.mock('../sidebar/GitRepoModal', () => ({ GitRepoModal: () => null }));
vi.mock('../sidebar/TextSourceModal', () => ({ TextSourceModal: () => null }));
vi.mock('../../contexts/MobileContext', () => ({ useIsMobileContext: () => false }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));
const showConfirm = vi.fn(async () => true);
const showPrompt = vi.fn(async (): Promise<string | null> => null);
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm, showPrompt }) }));
const updateConfluenceSource = vi.fn();
const handleToggleFilesSelection = vi.fn();
const deleteFiles = vi.fn(async () => undefined);
const deleteRssFeeds = vi.fn(async () => undefined);
const deleteConfluenceSources = vi.fn(async () => undefined);
const deleteGitRepoSources = vi.fn(async () => undefined);
const deleteWebSources = vi.fn(async () => undefined);
const handlePreviewSource = vi.fn();
const syncWebSourceNow = vi.fn(async () => undefined);
let webSources: Array<Record<string, unknown>> = [];
let rssFeeds: Array<Record<string, unknown>> = [];
let confluenceSources: Array<Record<string, unknown>> = [];
let gitRepoSources: Array<Record<string, unknown>> = [];
// The caller's role on the open KB, and the backend's resolved capabilities
// (undefined = an older backend); the real kbSourceRights decides from them.
let myRole: string | undefined = 'edit';
let capabilities: Record<string, boolean> | undefined;
let isGlobal = false;
let files: Array<Record<string, unknown>> = [{ id: 'f0', name: 'x.pdf', status: 'completed', origin: 'upload' }];
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ siteConfigs: {}, user: { id: 'u1', role: 'user' } }) }));
vi.mock('../../contexts/KbCoreContext', () => ({
  useKbCore: () => ({ currentKb: { id: 'kb1', isGlobal, visibility: isGlobal ? 'public' : 'private', userId: null, myRole, capabilities } }),
}));
vi.mock('../../contexts/KbDataContext', () => ({
  useKbData: () => ({
    fileMgmt: { files, uploads: [], filesLoaded: true, retryAllFailed: vi.fn(), fileInputRef: { current: null }, handleToggleFilesSelection, deleteFiles },
    webTools: { setToolTab: vi.fn(), searchResults: [], addWebsites: vi.fn(), setShowWebResults: vi.fn(), handlePreviewSource },
    rssFeeds, deleteRssFeeds, confluenceSources, updateConfluenceSource, deleteConfluenceSources, gitRepoSources, deleteGitRepoSources,
    webSources, deleteWebSources, syncWebSourceNow, syncingWebSourceIds: new Set(),
  }),
}));

describe('SourcesPanel', () => {
  it('bringt keinen eigenen Rahmen mehr mit — die rechte Spalte gehört der Shell', () => {
    // Bis zum Umzug auf `AppShellLayout` trug dieses Panel seinen eigenen
    // `SidebarShell`: <aside class="sidebar-shell--right"> mit eigener Breite,
    // eigenem Einklapp-Knopf und eigenem Zustand. Die Shell stellt diesen
    // Rahmen jetzt als `rightPanel` — zwei ineinander steckende Rahmen wären
    // zwei Knöpfe und zwei Breiten für eine Spalte.
    //
    // Der Oracle ist die Zuständigkeit, nicht die Ausgabe dieser Komponente:
    // dass die Spalte rechts hängt und `isRightSidebarOpen` führt, prüft
    // AppFrame.topic.test.tsx am `rightPanel`-Prop. Hier steht die
    // Gegenprobe, dass das Panel selbst nichts davon mitbringt.
    const { container } = render(<SourcesPanel />);
    expect(container.querySelector('aside')).toBeNull();
    expect(screen.getByTestId('sources-section')).toBeInTheDocument();
  });

  // Oracle without capabilities (older backend): RequireKBRole("edit") on the
  // add/upload/retry routes in internal/app/routes.go — a viewer offered these
  // controls only gets a 403.
  describe('edit controls follow the role', () => {
    beforeEach(() => { myRole = 'edit'; capabilities = undefined; isGlobal = false; files = [{ id: 'f1', name: 'a.pdf', status: 'error', origin: 'upload' }]; });

    // The column's title („Quellen hinzufügen" / „Quellen") is no longer the
    // panel's: it sits in the column header row AppFrame hands the
    // shell (AppFrame.topic.test) — the panel brings none of its own.
    it('an editor gets the add-sources grid and retry-all, without a title of its own', () => {
      render(<SourcesPanel />);
      expect(screen.getByTestId('sources-grid')).toBeInTheDocument();
      expect(screen.queryByText('addSources')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: /retryAllFailedShort/ })).toBeInTheDocument();
      expect(sectionProps.canManage).toBe(true);
    });

    it('a viewer gets the list only: no grid, no retry-all', () => {
      myRole = 'view';
      render(<SourcesPanel />);
      expect(screen.queryByTestId('sources-grid')).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /retryAllFailedShort/ })).not.toBeInTheDocument();
      expect(screen.getByTestId('sources-section')).toBeInTheDocument();
      expect(sectionProps.canManage).toBe(false);
    });

    it('a viewer of a KB with no sources gets the empty list, not the upload dropzone', () => {
      myRole = 'view'; files = [];
      render(<SourcesPanel />);
      expect(screen.queryByRole('button', { name: 'uploadFile' })).not.toBeInTheDocument();
      expect(screen.getByTestId('sources-section')).toBeInTheDocument();
    });
  });

  // Oracle: backend contract 2026-10-16 — capabilities.addSources (switchable
  // for viewers and editors) gates every control that CREATES a source;
  // capabilities.manageSources (fixed: edit and above) gates every control that
  // CHANGES one. The two are independent.
  describe('add and manage follow the two capabilities independently', () => {
    beforeEach(() => { isGlobal = false; files = [{ id: 'f1', name: 'a.pdf', status: 'error', origin: 'upload' }]; });

    it('a viewer with addSources gets the add grid, but no delete/retry', () => {
      myRole = 'view';
      capabilities = { seeSources: true, addSources: true, downloadSources: false, seeCitations: false, manageSources: false };
      render(<SourcesPanel />);
      expect(screen.getByTestId('sources-grid')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /retryAllFailedShort/ })).not.toBeInTheDocument();
      expect(sectionProps.canManage).toBe(false);
    });

    it('an editor without addSources gets delete/retry, but no add grid', () => {
      myRole = 'edit';
      capabilities = { seeSources: true, addSources: false, downloadSources: true, seeCitations: true, manageSources: true };
      render(<SourcesPanel />);
      expect(screen.queryByTestId('sources-grid')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: /retryAllFailedShort/ })).toBeInTheDocument();
      expect(sectionProps.canManage).toBe(true);
    });

    it('an editor without addSources and no sources gets the list, not the upload dropzone', () => {
      myRole = 'edit'; files = [];
      capabilities = { seeSources: true, addSources: false, downloadSources: true, seeCitations: true, manageSources: true };
      render(<SourcesPanel />);
      expect(screen.queryByRole('button', { name: 'uploadFile' })).not.toBeInTheDocument();
      expect(screen.getByTestId('sources-section')).toBeInTheDocument();
    });
  });

  // Oracle: go-backend routes.go — the add routes (POST …/files, …/text,
  // …/add-sources, …/rss, …) sit on the add-sources gate alone; nothing
  // refuses a global KB (files.Handler only applies the global file limit).
  // So the add controls follow addSources on a global KB too.
  describe('a global KB', () => {
    beforeEach(() => { isGlobal = true; files = [{ id: 'f1', name: 'a.pdf', status: 'completed', origin: 'upload' }]; });

    it('offers the add grid to a caller with addSources', () => {
      myRole = 'admin';
      capabilities = { seeSources: true, addSources: true, downloadSources: true, seeCitations: true, manageSources: true };
      render(<SourcesPanel />);
      expect(screen.getByTestId('sources-grid')).toBeInTheDocument();
    });

    it('offers no add grid without addSources', () => {
      myRole = 'view';
      capabilities = { seeSources: true, addSources: false, downloadSources: true, seeCitations: true, manageSources: false };
      render(<SourcesPanel />);
      expect(screen.queryByTestId('sources-grid')).not.toBeInTheDocument();
    });
  });

  // Oracle: backend contract 2026-10-16 — downloadSources is handed to the
  // list, which drops Download and the previews without it (SourcesSection.test).
  it.each([true, false])('hands downloadSources=%s to the list', (download) => {
    isGlobal = false;
    capabilities = { seeSources: true, addSources: false, downloadSources: download, seeCitations: true, manageSources: false };
    render(<SourcesPanel />);
    expect(sectionProps.canDownload).toBe(download);
  });
});

// The two modes (sourceSelection.ts). Oracles: the user's decisions —
// "Auswählen" opens with the sources the chat currently uses ticked, Confirm
// makes the ticked set the chat filter, Cancel leaves it as it was; removing is
// a separate mode, started from one row's Remove, ticked rows red, one confirm.
describe('SourcesPanel modes', () => {
  const startFilter = () => act(() => { (sectionProps.onStartSelection as () => void)(); });
  const startRemoval = (key: string) => act(() => { (sectionProps.onStartRemoval as (k: string) => void)(key); });
  const tick = (key: string, on: boolean) => act(() => { (sectionProps.onToggleSelected as (k: string, on: boolean) => void)(key, on); });
  const keys = () => [...(sectionProps.selection as Set<string>)].sort();

  beforeEach(() => {
    myRole = 'edit'; capabilities = undefined; isGlobal = false;
    files = [
      { id: 'f1', name: 'a.pdf', status: 'completed', origin: 'upload', selected: true },
      { id: 'f2', name: 'b.pdf', status: 'completed', origin: 'upload', selected: false },
      { id: 'r1', name: 'item', status: 'completed', origin: 'rss', rssFeedId: 'feed-1', selected: true },
      { id: 'c1', name: 'page', status: 'completed', origin: 'confluence', selected: false },
    ];
    rssFeeds = [{ id: 'feed-1', title: 'Feed', url: 'https://x/feed' }];
    confluenceSources = []; gitRepoSources = []; webSources = [];
    deleteWebSources.mockClear();
    handleToggleFilesSelection.mockClear(); deleteFiles.mockClear(); deleteRssFeeds.mockClear(); showConfirm.mockClear();
    deleteConfluenceSources.mockClear(); deleteGitRepoSources.mockClear();
  });

  it('both are off by default: no bar, and the list gets no selection', () => {
    render(<SourcesPanel />);
    expect(sectionProps.selection).toBeNull();
    expect(screen.queryByRole('toolbar')).not.toBeInTheDocument();
  });

  describe('filter mode ("Auswählen")', () => {
    it('opens with the sources the chat currently uses ticked', () => {
      render(<SourcesPanel />);
      startFilter();
      expect(keys()).toEqual(['file:f1', 'rss:feed-1']);
      expect(sectionProps.selectionTone).toBe('default');
      expect(screen.getByRole('toolbar', { name: 'selectSources' })).toBeInTheDocument();
    });

    it('offers no remove action', () => {
      render(<SourcesPanel />);
      startFilter();
      expect(screen.queryByRole('button', { name: 'removeSelected' })).not.toBeInTheDocument();
    });

    it('Cancel leaves the mode without touching the chat filter', async () => {
      render(<SourcesPanel />);
      startFilter();
      tick('file:f2', true);
      await userEvent.click(screen.getByRole('button', { name: 'cancel' }));
      expect(sectionProps.selection).toBeNull();
      expect(handleToggleFilesSelection).not.toHaveBeenCalled();
    });

    it('Confirm makes the ticked rows the chat filter; files of a source the list does not know stay as they were', async () => {
      render(<SourcesPanel />);
      startFilter();
      tick('file:f2', true);
      tick('rss:feed-1', false);
      await userEvent.click(screen.getByRole('button', { name: 'confirmSourceSelection' }));
      expect(handleToggleFilesSelection).toHaveBeenCalledWith(['f1', 'f2'], true);
      expect(handleToggleFilesSelection).toHaveBeenCalledWith(['r1'], false);
      expect(handleToggleFilesSelection.mock.calls.flatMap(c => c[0])).not.toContain('c1');
      expect(sectionProps.selection).toBeNull();
    });

    it('cannot confirm an empty set — a turn needs a source', () => {
      render(<SourcesPanel />);
      startFilter();
      tick('file:f1', false);
      tick('rss:feed-1', false);
      expect(screen.getByRole('button', { name: 'confirmSourceSelection' })).toBeDisabled();
    });

    it('cannot confirm a set whose rows hold no file — an empty feed alone', () => {
      rssFeeds = [{ id: 'feed-1', title: 'Feed', url: 'https://x/feed' }, { id: 'feed-2', title: 'Leer', url: 'https://x/empty' }];
      files = files.filter(f => f.origin !== 'confluence');
      render(<SourcesPanel />);
      startFilter();
      tick('file:f1', false);
      tick('rss:feed-1', false);
      expect(keys()).toEqual(['rss:feed-2']);
      expect(screen.getByRole('button', { name: 'confirmSourceSelection' })).toBeDisabled();
    });

    it('can confirm while files the mode leaves alone (a Confluence file without its space) stay selected', () => {
      files = files.map(f => f.id === 'c1' ? { ...f, selected: true } : f);
      render(<SourcesPanel />);
      startFilter();
      tick('file:f1', false);
      tick('rss:feed-1', false);
      expect(screen.getByRole('button', { name: 'confirmSourceSelection' })).toBeEnabled();
    });

    it('Select all ticks every selectable row, then clears them again', async () => {
      render(<SourcesPanel />);
      startFilter();
      await userEvent.click(screen.getByRole('button', { name: 'selectAll' }));
      expect(keys()).toEqual(['file:f1', 'file:f2', 'rss:feed-1']);
      await userEvent.click(screen.getByRole('button', { name: 'deselectAll' }));
      expect(keys()).toEqual([]);
    });

    it('is there for a viewer too', () => {
      myRole = 'view';
      render(<SourcesPanel />);
      startFilter();
      expect(screen.getByRole('button', { name: 'confirmSourceSelection' })).toBeEnabled();
    });
  });

  describe('remove mode (a row\'s "Entfernen")', () => {
    it('opens with only that row ticked, in the destructive tone, and no filter controls', () => {
      render(<SourcesPanel />);
      startRemoval('file:f2');
      expect(keys()).toEqual(['file:f2']);
      expect(sectionProps.selectionTone).toBe('destructive');
      expect(screen.getByRole('toolbar', { name: 'removeSources' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'confirmSourceSelection' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'selectAll' })).not.toBeInTheDocument();
    });

    it('asks once, then removes the ticked files and feeds and leaves the mode', async () => {
      render(<SourcesPanel />);
      startRemoval('file:f2');
      tick('rss:feed-1', true);
      await userEvent.click(screen.getByRole('button', { name: 'removeSelected' }));
      expect(showConfirm).toHaveBeenCalledTimes(1);
      expect(deleteFiles).toHaveBeenCalledWith(['f2']);
      expect(deleteRssFeeds).toHaveBeenCalledWith(['feed-1']);
      // Files first: the feed delete re-reads the file list.
      expect(deleteFiles.mock.invocationCallOrder[0]).toBeLessThan(deleteRssFeeds.mock.invocationCallOrder[0]);
      expect(handleToggleFilesSelection).not.toHaveBeenCalled();
      expect(sectionProps.selection).toBeNull();
    });

    it('a declined confirm removes nothing and stays in the mode', async () => {
      showConfirm.mockResolvedValueOnce(false);
      render(<SourcesPanel />);
      startRemoval('file:f2');
      await userEvent.click(screen.getByRole('button', { name: 'removeSelected' }));
      expect(deleteFiles).not.toHaveBeenCalled();
      expect(sectionProps.selection).not.toBeNull();
    });

    it('cannot remove an empty set', () => {
      render(<SourcesPanel />);
      startRemoval('file:f2');
      tick('file:f2', false);
      expect(screen.getByRole('button', { name: 'removeSelected' })).toBeDisabled();
    });
  });

  // Confluence spaces and git repositories are rows of both modes now: a
  // row stands for the files that carry its id (confluenceSourceId,
  // gitRepoSourceId), exactly like an RSS feed's.
  describe('Confluence and git rows', () => {
    beforeEach(() => {
      confluenceSources = [{ id: 'conf-1', spaceKey: 'HRZ' }];
      gitRepoSources = [{ id: 'git-1', repoUrl: 'https://x/repo.git' }];
      files = [
        { id: 'f1', name: 'a.pdf', status: 'completed', origin: 'upload', selected: true },
        { id: 'c1', name: 'page', status: 'completed', origin: 'confluence', confluenceSourceId: 'conf-1', selected: false },
        { id: 'g1', name: 'README.md', status: 'completed', origin: 'git', gitRepoSourceId: 'git-1', selected: true },
      ];
      rssFeeds = [];
    });

    it('the filter mode opens with the synced rows the chat uses ticked, and Confirm writes their files', async () => {
      render(<SourcesPanel />);
      startFilter();
      expect(keys()).toEqual(['file:f1', 'git:git-1']);
      tick('confluence:conf-1', true);
      tick('git:git-1', false);
      await userEvent.click(screen.getByRole('button', { name: 'confirmSourceSelection' }));
      expect(handleToggleFilesSelection).toHaveBeenCalledWith(['f1', 'c1'], true);
      expect(handleToggleFilesSelection).toHaveBeenCalledWith(['g1'], false);
    });

    it('the remove mode removes the ticked spaces and repositories, after the files', async () => {
      render(<SourcesPanel />);
      startRemoval('confluence:conf-1');
      tick('git:git-1', true);
      tick('file:f1', true);
      await userEvent.click(screen.getByRole('button', { name: 'removeSelected' }));
      expect(showConfirm).toHaveBeenCalledWith(expect.stringContaining('removeSyncedSourcesNote'), 'removeSelected', expect.anything());
      expect(deleteFiles).toHaveBeenCalledWith(['f1']);
      expect(deleteConfluenceSources).toHaveBeenCalledWith(['conf-1']);
      expect(deleteGitRepoSources).toHaveBeenCalledWith(['git-1']);
      expect(deleteFiles.mock.invocationCallOrder[0]).toBeLessThan(deleteConfluenceSources.mock.invocationCallOrder[0]);
    });
  });

  // A Confluence source can be given a name of its own from its details
  // dialog: an empty answer goes back to the automatic name, cancelling or an
  // unchanged name saves nothing.
  describe('renaming a Confluence source', () => {
    beforeEach(() => {
      myRole = 'admin';
      confluenceSources = [{
        id: 'conf-1', kbId: 'kb1', spaceKey: 'VERW002', spaceName: 'Verwaltung', rootPageTitle: null, displayName: null, issue: null,
        status: 'active', syncSchedule: 'manual', nextSyncAt: null, lastSyncedAt: null, pageCount: 0, syncProgress: 0, syncTotal: 0,
        errorMessage: null, createdAt: '2026-06-12T00:00:00Z',
      }];
      files = [];
      rssFeeds = [];
      gitRepoSources = [];
      webSources = [];
      updateConfluenceSource.mockClear();
      showPrompt.mockReset();
    });

    const openAndRename = async () => {
      render(<SourcesPanel />);
      act(() => openSourceDetails({ kind: 'confluence', id: 'conf-1' }));
      await userEvent.click(await screen.findByRole('button', { name: 'rename' }));
    };

    it('starts from the name shown, and saves the trimmed answer', async () => {
      showPrompt.mockResolvedValueOnce('  Mein Handbuch ');
      await openAndRename();
      expect(showPrompt).toHaveBeenCalledWith('sourceNamePrompt', 'Verwaltung', 'rename', expect.objectContaining({ validate: expect.any(Function) }));
      expect(updateConfluenceSource).toHaveBeenCalledWith('conf-1', { displayName: 'Mein Handbuch' });
    });

    it('an empty answer clears the name', async () => {
      confluenceSources = [{ ...confluenceSources[0], displayName: 'Mein Handbuch' }];
      showPrompt.mockResolvedValueOnce('');
      await openAndRename();
      expect(updateConfluenceSource).toHaveBeenCalledWith('conf-1', { displayName: '' });
    });

    it.each([['cancelled', null], ['unchanged', 'Verwaltung']])('saves nothing when it is %s', async (_label, answer) => {
      showPrompt.mockResolvedValueOnce(answer);
      await openAndRename();
      expect(updateConfluenceSource).not.toHaveBeenCalled();
    });

    it('refuses a name over 200 characters', async () => {
      showPrompt.mockResolvedValueOnce(null);
      await openAndRename();
      const validate = (showPrompt.mock.calls[0] as unknown as [string, string, string, { validate: (v: string) => string | null }])[3].validate;
      expect(validate('x'.repeat(200))).toBeNull();
      expect(validate('x'.repeat(201))).toBe('sourceNameTooLong');
    });

    it('offers no Rename to a caller who cannot manage sources', async () => {
      myRole = 'view';
      render(<SourcesPanel />);
      act(() => openSourceDetails({ kind: 'confluence', id: 'conf-1' }));
      await screen.findByTestId('source-details-sync');
      expect(screen.queryByRole('button', { name: 'rename' })).toBeNull();
    });
  });

  // Oracle: the decision that a web source (a crawl, a fetched page) is a
  // row like an RSS feed — its pages fold into it, it takes part in both
  // modes, and removing it removes the source (its pages with it).
  describe('web source rows', () => {
    beforeEach(() => {
      webSources = [{ id: 'web-1', kind: 'page', url: 'https://example.org/a', syncSchedule: 'manual', status: 'active', pageCount: 1 }];
      files = [
        { id: 'f1', name: 'a.pdf', status: 'completed', origin: 'upload', selected: true },
        { id: 'w1', name: 'A_9e33e985.md', status: 'completed', origin: 'url', webSourceId: 'web-1', selected: false, createdAt: '2026-12-01T09:00:00Z' },
      ];
      rssFeeds = [];
    });

    it('folds the page into its source row, in the filter mode too', async () => {
      render(<SourcesPanel />);
      startFilter();
      expect(keys()).toEqual(['file:f1']);
      tick('web:web-1', true);
      await userEvent.click(screen.getByRole('button', { name: 'confirmSourceSelection' }));
      expect(handleToggleFilesSelection).toHaveBeenCalledWith(['f1', 'w1'], true);
    });

    // Oracle: the decision that a single website has no list: it opens as its page.
    it.each([
      ['alone', []],
      // Its new copy, still indexed (or failed), is no second page.
      ['while a changed page is indexed again', [{ id: 'w2', name: 'A_9e33e985.md', status: 'processing', origin: 'url', webSourceId: 'web-1', createdAt: '2026-12-02T09:00:00Z' }]],
    ])('opens a one-page website as its page, %s', (_, more) => {
      files = [...more, ...files] as typeof files;
      handlePreviewSource.mockClear();
      render(<SourcesPanel />);
      act(() => (sectionProps.onViewSource as (x: unknown) => void)({ kind: 'web', source: { ...webSources[0], lastSyncedAt: null, createdAt: '2026-12-01T09:00:00Z' } }));
      expect(screen.queryByTestId('source-details-summary')).toBeNull();
      expect(handlePreviewSource).toHaveBeenCalledWith(expect.objectContaining({ id: 'w1' }), undefined, { websiteId: 'web-1' });
    });

    it('the remove mode removes the ticked web source', async () => {
      render(<SourcesPanel />);
      startRemoval('web:web-1');
      await userEvent.click(screen.getByRole('button', { name: 'removeSelected' }));
      expect(deleteWebSources).toHaveBeenCalledWith(['web-1']);
      expect(deleteFiles).toHaveBeenCalledWith([]);
    });
  });
});
