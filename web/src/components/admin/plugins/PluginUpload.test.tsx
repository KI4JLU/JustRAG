import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { beforeEach, expect, it, vi } from 'vitest';
import { translations } from '../../../i18n/translations';
import { AdminHarness } from '../../../test/AdminHarness';
import type { PluginDetail, PluginSnapshot } from '../../../hooks/useAgentPlugins';
import { adminPluginsUrl } from '../../../hooks/useAgentPlugins';

vi.mock('axios', async original => {
    const { default: actual } = await original<typeof import('axios')>();
    return { default: { get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn(), isAxiosError: actual.isAxiosError } };
});
const theme = { language: 'de', t: (key: string) => translations[key as keyof typeof translations]?.de ?? key };
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn() }) }));
vi.mock('../../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn() }) }));

const first = 'a'.repeat(64);
const second = 'b'.repeat(64);
const itemUrl = adminPluginsUrl + '/u1';
const skill: PluginSnapshot = {
    manifest: { name: '', description: '', version: '' }, instruction: '', agents: [], connectors: {}, warnings: [],
    skills: [{ name: 'literature-review', description: 'Research a topic', body: '# Coordinate',
        definition: '---\nname: literature-review\ndescription: Research a topic\nlicense: Apache-2.0\n---\n# Coordinate',
        files: { 'references/researcher.md': 'Researcher', 'references/report-writer.md': 'Writer' } }],
};
function uploadedPlugin(): PluginDetail {
    return { id: 'u1', name: 'literature-review', description: '', source: 'upload', repository_url: null, branch: null,
        has_credential: false, sync_schedule: 'manual', auto_activate: false, webhook_enabled: false,
        webhook_path: '/api/webhooks/agent-plugins/u1', last_sync_at: '2026-12-15T10:00:00Z', last_sync_trigger: 'upload',
        last_sync_status: 'draft', last_sync_error: null, enabled: false, available_to: 'all', live_commit: null, newest_commit: first,
        state: 'draft', agent_count: 0, skill_count: 1, connector_count: 0, live: null, draft: skill,
        revisions: [{ commit: first, fetched_at: '2026-12-15T10:00:00Z' }], connector_settings: [] };
}
let detail: PluginDetail;
let catalog: PluginDetail[];
beforeEach(() => {
    vi.resetAllMocks();
    detail = uploadedPlugin();
    catalog = [];
    Element.prototype.scrollIntoView = vi.fn();
    vi.mocked(axios.get).mockImplementation(async url => {
        if (url === adminPluginsUrl) return { data: catalog };
        if (url === itemUrl) return { data: detail };
        if (url.endsWith('/site-config')) return { data: { agent_chat_enabled: 'true', agent_plugin_allowed_sources: '[]' } };
        if (url.endsWith('/admin/agents')) return { data: [{ id: 'atlas', model: 'm', tools: [], defaults: {},
            settings: { name: 'Atlas', description: '', availability: 'all', max_steps: null } }] };
        throw new Error('Unexpected read: ' + url);
    });
});
const open = () => render(<AdminHarness section="agents" userRole="superadmin" />);
const footer = () => within(document.querySelector<HTMLElement>('[data-slot="settings-dialog-footer"]')!);
const picker = () => document.querySelector<HTMLInputElement>('input[type="file"]')!;
const zip = (name = 'literature-review.zip') => new File(['PK'], name, { type: 'application/zip' });
const sent = () => {
    const [url, body] = vi.mocked(axios.post).mock.lastCall!;
    return { url, file: (body as FormData).get('file') };
};

it('uploads a skill zip from the catalog and opens its draft for review and activation', async () => {
    open();
    expect(await screen.findByText(theme.t('pluginUploadTitle'))).toBeVisible();
    expect(footer().getByRole('button', { name: 'ZIP hochladen' })).toBeEnabled();
    vi.mocked(axios.post).mockResolvedValueOnce({ data: { id: 'u1', commit: first } });
    const file = zip();
    await userEvent.upload(picker(), file);
    expect(sent()).toEqual({ url: adminPluginsUrl + '/upload', file });
    // The draft opens like a synced one: files to review, no Git source or sync.
    expect(await screen.findByText(theme.t('pluginUploadFooterHint'))).toBeVisible();
    expect(screen.queryByLabelText('Repository-URL')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Jetzt synchronisieren' })).toBeNull();
    expect(footer().getByRole('button', { name: 'Neue Version hochladen' })).toBeEnabled();
    // The row is the last upload already: its status, not the trigger.
    expect(screen.getByText(theme.t('pluginLastUpload')).closest('[data-slot="settings-row"]')).toHaveTextContent(theme.t('pluginDraft') + ' · ');
    vi.mocked(axios.post).mockResolvedValueOnce({ data: null });
    await userEvent.click(screen.getByRole('button', { name: 'Aktivieren' }));
    expect(axios.post).toHaveBeenLastCalledWith(itemUrl + '/activate', { commit: first });
});

it('refuses other files and oversized zips without a request, and shows the server refusal', async () => {
    open();
    await screen.findByText(theme.t('pluginUploadTitle'));
    await userEvent.upload(picker(), zip('notes.txt'), { applyAccept: false });
    expect(await screen.findByText(theme.t('pluginUploadZipOnly'))).toBeVisible();
    const big = zip();
    Object.defineProperty(big, 'size', { value: 8 * 1024 * 1024 + 1 });
    await userEvent.upload(picker(), big);
    expect(await screen.findByText(theme.t('pluginUploadTooLarge'))).toBeVisible();
    expect(axios.post).not.toHaveBeenCalled();
    vi.mocked(axios.post).mockRejectedValueOnce({ isAxiosError: true, response: { status: 422, data: { error: 'agent_plugin_invalid_snapshot' } } });
    await userEvent.upload(picker(), zip());
    expect(await screen.findByText(theme.t('pluginInvalid'))).toBeVisible();
    expect(screen.getByText(/Noch keine Plugins/)).toBeVisible();
});

it('lists an uploaded plugin without a repository and adds a new version as a draft beside the live one', async () => {
    detail = { ...detail, live_commit: first, state: 'synced', live: skill, draft: null, enabled: true };
    catalog = [detail];
    open();
    const edit = await screen.findByRole('button', { name: 'Bearbeiten · literature-review' });
    const row = within(edit.closest<HTMLElement>('[data-slot="item"]')!);
    expect(row.getByText('Hochgeladen · 1 Skill · Alle Nutzer')).toBeVisible();
    expect(row.getByText('Aktiv')).toBeVisible();
    expect(row.queryByText('Synchronisiert')).toBeNull();
    await userEvent.click(edit);
    await screen.findByText(theme.t('pluginUploadVersionTitle'));
    // Uploads have versions, not commits and syncs.
    expect(screen.getByText('Letzter Upload')).toBeVisible();
    expect(screen.getAllByText('Aktive Version').length).toBeGreaterThan(0);
    expect(screen.getByText('Neueste Version')).toBeVisible();
    for (const git of ['Letzte Synchronisierung', 'Aktiver Commit', 'Neuester Commit', 'Synchronisiert']) expect(screen.queryByText(git)).toBeNull();
    vi.mocked(axios.post).mockImplementationOnce(async () => {
        detail = { ...detail, newest_commit: second, state: 'draft', draft: skill,
            revisions: [{ commit: second, fetched_at: '2026-12-15T11:00:00Z' }, ...detail.revisions] };
        return { data: { id: 'u1', commit: second } };
    });
    await userEvent.upload(picker(), zip());
    expect(sent().url).toBe(itemUrl + '/upload');
    expect(await screen.findByText(theme.t('pluginWaiting'))).toBeVisible();
    await waitFor(() => expect(screen.getAllByText(second).length).toBeGreaterThan(0));
    expect(screen.getAllByText(first).length).toBeGreaterThan(0);
    // The review shows the whole SKILL.md: the agent can Read its frontmatter too.
    await userEvent.click(screen.getByRole('tab', { name: /^Inhalt/ }));
    await userEvent.click(screen.getByRole('button', { name: 'skills/literature-review/SKILL.md' }));
    expect(screen.getByText(/license: Apache-2\.0/)).toBeVisible();
});

it('takes no new version while settings are unsaved, and shows a refused version on every tab', async () => {
    detail = { ...detail, live_commit: first, state: 'synced', live: skill, draft: null };
    catalog = [detail];
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Bearbeiten · literature-review' }));
    await screen.findByText(theme.t('pluginUploadVersionTitle'));
    await userEvent.click(screen.getByRole('switch', { name: 'Plugin aktivieren' }));
    expect(footer().getByRole('button', { name: 'Neue Version hochladen' })).toBeDisabled();
    await userEvent.upload(picker(), zip());
    expect(axios.post).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('switch', { name: 'Plugin aktivieren' }));
    await userEvent.click(screen.getByRole('tab', { name: /^Inhalt/ }));
    vi.mocked(axios.post).mockRejectedValueOnce({ isAxiosError: true, response: { status: 422, data: { error: 'agent_plugin_invalid_snapshot' } } });
    await userEvent.upload(picker(), zip());
    expect(await screen.findByText(theme.t('pluginInvalid'))).toBeVisible();
});

it('offers only the switch and the audience of a skill that ships with Atlas', async () => {
    detail = { ...detail, name: 'Deep Research', source: 'platform', live_commit: first, state: 'synced', live: skill, draft: null, enabled: true,
        last_sync_at: null, last_sync_trigger: null, last_sync_status: null };
    catalog = [detail];
    open();
    const edit = await screen.findByRole('button', { name: 'Bearbeiten · Deep Research' });
    const row = within(edit.closest<HTMLElement>('[data-slot="item"]')!);
    expect(row.getByText('In Atlas enthalten · 1 Skill · Alle Nutzer')).toBeVisible();
    expect(row.getByText('Aktiv')).toBeVisible();
    await userEvent.click(edit);
    expect(await screen.findByText(theme.t('pluginPlatformHint'))).toBeVisible();
    for (const key of ['pluginUploadVersionTitle', 'pluginHistory', 'pluginDelete', 'pluginSync']) expect(screen.queryByText(theme.t(key))).toBeNull();
    await userEvent.click(screen.getByRole('switch', { name: theme.t('pluginEnabled') }));
    vi.mocked(axios.put).mockResolvedValueOnce({});
    await userEvent.click(footer().getByRole('button', { name: theme.t('saveSettings') }));
    expect(axios.put).toHaveBeenCalledWith(itemUrl, { enabled: false });
});
