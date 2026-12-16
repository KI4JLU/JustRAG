import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { beforeEach, expect, it, vi } from 'vitest';
import { translations } from '../../../i18n/translations';
import { AdminHarness } from '../../../test/AdminHarness';
import type { PluginDetail, PluginSnapshot } from '../../../hooks/useAgentPlugins';
import { adminPluginsUrl } from '../../../hooks/useAgentPlugins';
import AdminUI from '../AdminUI';

vi.mock('axios', async original => {
    const { default: actual } = await original<typeof import('axios')>();
    return { default: { get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn(), isAxiosError: actual.isAxiosError } };
});
const theme = { language: 'de', t: (key: string) => translations[key as keyof typeof translations]?.de ?? key };
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = { success: vi.fn(), error: vi.fn() };
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
const modal = { showConfirm: vi.fn() };
vi.mock('../../../contexts/ModalContext', () => ({ useModalContext: () => modal }));

const first = '1'.repeat(40);
const next = '2'.repeat(40);
const itemUrl = adminPluginsUrl + '/p1';
const markup = '<img alt="Repository example" src="fixture.png">';
const snapshot: PluginSnapshot = {
    manifest: { name: 'Kalender', description: 'Fristen', version: '2' }, instruction: 'Shared ' + markup,
    agents: [{ name: 'rechner', description: 'Berechnet Fristen', max_steps: 7, body: 'Agent ' + markup, path: 'agents/rechner.md' }],
    skills: [{ name: 'tage', description: 'Zählt Tage', body: 'Skill ' + markup, files: { 'scripts/tage.py': 'Script ' + markup } }],
    connectors: { wiki: { type: 'http', url: 'https://wiki.example/new' } }, warnings: ['Warnung ' + markup],
};
function plugin(): PluginDetail {
    return { id: 'p1', name: 'Studienhilfe', description: 'Fristen', source: 'git', repository_url: 'https://git.example/study', branch: 'main',
        has_credential: false, sync_schedule: 'manual', auto_activate: false, webhook_enabled: false,
        webhook_path: '/api/webhooks/agent-plugins/p1', last_sync_at: null, last_sync_trigger: null, last_sync_status: null, last_sync_error: null,
        enabled: false, available_to: 'all', live_commit: first, newest_commit: first, state: 'synced', agent_count: 1,
        skill_count: 1, connector_count: 1, live: snapshot, draft: null, revisions: [{ commit: first, fetched_at: '2026-12-01T10:00:00Z' }],
        connector_settings: [{ name: 'wiki', url: 'https://wiki.example/new', enabled: false, policy: 'always_ask', has_secret: true }] };
}
let detail: PluginDetail;
let catalog: PluginDetail[];
beforeEach(() => {
    vi.resetAllMocks();
    detail = plugin();
    catalog = [detail];
    Element.prototype.scrollIntoView = vi.fn();
    vi.mocked(axios.get).mockImplementation(async url => {
        if (url === adminPluginsUrl) return { data: catalog };
        if (url === itemUrl) return { data: detail };
        if (url.endsWith('/site-config')) return { data: { agent_chat_enabled: 'true', agent_plugin_allowed_sources: '["https://git.example"]' } };
        if (url.endsWith('/admin/agents')) return { data: [{ id: 'atlas', model: 'admin-only', tools: [],
            defaults: {}, settings: { name: 'Atlas', description: '', availability: 'all', max_steps: null } }] };
        throw new Error('Unexpected read: ' + url);
    });
});
const open = () => render(<AdminHarness section="agents" userRole="superadmin" />);
const footer = () => within(document.querySelector<HTMLElement>('[data-slot="settings-dialog-footer"]')!);
const click = (name: string) => userEvent.click(screen.getByRole('button', { name }));
const change = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
async function openEditor() {
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' }));
    await screen.findByRole('button', { name: 'Jetzt synchronisieren' });
}
async function tab(name: string) { await userEvent.click(screen.getByRole('tab', { name: new RegExp('^' + name) })); }
const editAgent = async () => userEvent.click(await screen.findByRole('button', { name: 'Atlas bearbeiten' }));
async function select(label: string, option: string) {
    fireEvent.keyDown(screen.getByRole('combobox', { name: label }), { key: 'ArrowDown' });
    await userEvent.click(screen.getByRole('option', { name: option }));
}

it('opens an empty catalog, saves only source prefixes and explains a source refusal on add', async () => {
    catalog = [];
    open();
    expect(await screen.findByText(/Noch keine Plugins/)).toBeVisible();
    await editAgent();
    change('Freigegebene Git-Quellen', 'https://git.example\n https://other.example/team ');
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(axios.post).toHaveBeenLastCalledWith(expect.stringMatching(/site-config$/),
        { configs: { agent_plugin_allowed_sources: '["https://git.example","https://other.example/team"]' } });
    await click('Fertig');
    await userEvent.click(footer().getByRole('button', { name: 'Plugin hinzufügen' }));
    change('Name', 'Studienhilfe');
    change('Repository-URL', 'https://unlisted.example/study');
    vi.mocked(axios.post).mockRejectedValueOnce({ isAxiosError: true, response: { status: 403, data: { error: 'agent_plugin_source_denied' } } });
    await userEvent.click(footer().getByRole('button', { name: 'Plugin hinzufügen' }));
    expect(await screen.findByText(theme.t('pluginSourceDenied'))).toBeVisible();
    change('Repository-URL', detail.repository_url!);
    vi.mocked(axios.post).mockResolvedValueOnce({ data: { id: detail.id } });
    await userEvent.click(footer().getByRole('button', { name: 'Plugin hinzufügen' }));
    expect(await screen.findByRole('button', { name: 'Jetzt synchronisieren' })).toBeVisible();
    expect(axios.post).toHaveBeenLastCalledWith(adminPluginsUrl, { name: detail.name, repository_url: detail.repository_url, branch: 'main' });
});

it('renders a large catalog, with source, counts, state and a lightweight edit action per plugin', async () => {
    catalog = Array.from({ length: 110 }, (_, n) => ({ ...detail, id: 'p' + n, name: 'Plugin ' + n }));
    open();
    // The rows arrive in chunks over later turns: a slow runner needs more than the default second.
    const last = await screen.findByRole('button', { name: 'Bearbeiten · Plugin 109' }, { timeout: 10_000 });
    const row = within(last.closest<HTMLElement>('[data-slot="item"]')!);
    expect(row.getByText('Deaktiviert')).toBeVisible();
    expect(row.getByText('git.example/study')).toBeVisible();
    expect(row.getByText('· main · 1 Agent · 1 Skill · 1 Konnektor · Alle Nutzer')).toBeVisible();
    expect(row.queryByRole('combobox')).toBeNull();
});

it('lets an admin manage plugins and reserves global configuration edits for superadmins', async () => {
    render(<AdminUI open section="agents" onOpenChange={vi.fn()} onSectionChange={vi.fn()}
        user={{ id: 'a', username: 'admin', role: 'admin' }} />);
    expect(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' })).toBeVisible();
    await editAgent();
    expect(screen.getByLabelText('Freigegebene Git-Quellen')).toHaveAttribute('readonly');
    expect(screen.getByRole('switch', { name: 'Agenten-Chat aktivieren' })).toBeDisabled();
    expect(await screen.findByDisplayValue('Atlas')).toBeEnabled();
    await click('Fertig');
    await click('Bearbeiten · Studienhilfe');
    expect(await screen.findByRole('switch', { name: 'Plugin aktivieren' })).toBeEnabled();
});

it('syncs a draft, reviews escaped files and warnings, activates the reviewed SHA and rolls back', async () => {
    vi.mocked(axios.post).mockImplementation(async (url, body) => {
        if (url === itemUrl + '/sync') {
            detail = { ...detail, newest_commit: next, state: 'draft', draft: snapshot,
                revisions: [{ commit: next, fetched_at: '2026-12-02T10:00:00Z' }, ...detail.revisions] };
            return { data: { commit: next } };
        }
        const { commit } = body as { commit: string };
        detail = { ...detail, live_commit: commit, draft: commit === next ? null : snapshot, state: commit === next ? 'synced' : 'draft' };
        return { data: null };
    });
    await openEditor();
    await click('Jetzt synchronisieren');
    expect(await screen.findByText(theme.t('pluginWaiting'))).toBeVisible();
    await tab('Inhalt');
    expect(screen.getByText('Warnung ' + markup)).toBeVisible();
    expect(screen.getByText('Agent ' + markup)).toBeVisible();
    await click('skills/tage/SKILL.md');
    expect(screen.getByText('Skill ' + markup)).toBeVisible();
    await click('skills/tage/scripts/tage.py');
    expect(screen.getByText('Script ' + markup)).toBeVisible();
    expect(screen.getByText(theme.t('pluginScriptNote'))).toBeVisible();
    await click('AGENTS.md');
    expect(screen.getByText('Shared ' + markup)).toBeVisible();
    expect(screen.queryByRole('img', { name: 'Repository example' })).toBeNull();
    await tab('Agenten');
    expect(screen.getByText('Max. 7 Schritte')).toBeVisible();
    await tab('Skills');
    expect(screen.getByText('mit Skript')).toBeVisible();
    await tab('Übersicht');
    await click('Aktivieren');
    const rollback = await screen.findByRole('button', { name: 'Diese Version aktivieren' });
    expect(axios.post).toHaveBeenLastCalledWith(itemUrl + '/activate', { commit: next });
    expect(screen.queryByText(theme.t('pluginWaiting'))).toBeNull();
    await userEvent.click(rollback);
    expect(await screen.findByText(theme.t('pluginWaiting'))).toBeVisible();
    expect(axios.post).toHaveBeenLastCalledWith(itemUrl + '/activate', { commit: first });
    await click('Fertig');
    expect(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' })).toBeVisible();
});

it.each([
    { tools: [], label: 'Keine Werkzeuge' },
    { tools: ['kb_search', 'load_skill'], label: 'kb_search, load_skill' },
])('compares the draft permissions ($label) with the live default for the same subagent', async ({ tools, label }) => {
    const agent = snapshot.agents![0];
    const liveAgent = { ...agent, tools: null };
    const draftAgent = { ...agent, tools };
    detail = { ...detail, live: { ...snapshot, agents: [liveAgent] }, draft: { ...snapshot, agents: [draftAgent] },
        state: 'draft', newest_commit: next };
    await openEditor();
    await tab('Agenten');
    expect(screen.getByText(`Werkzeuge: ${label} · Aktiver Commit: Glob, Grep, Read, load_skill (Standard)`)).toBeVisible();
    await select('Version ansehen', 'Aktiver Commit');
    await tab('Agenten');
    expect(screen.getByText(`Werkzeuge: Glob, Grep, Read, load_skill (Standard) · Entwurf: ${label}`)).toBeVisible();
});

it.each(['keep', 'replace', 'clear'])('saves availability and connector changes with %s token semantics', async mode => {
    await openEditor();
    await userEvent.click(screen.getByRole('switch', { name: 'Plugin aktivieren' }));
    await select('Verfügbar für', 'Nur Admins');
    await tab('Konnektoren');
    await select('Freigabe', 'Immer erlauben');
    await userEvent.click(screen.getByRole('switch', { name: 'Aktiviert' }));
    expect(screen.getByLabelText('Bearer-Token')).toHaveValue('');
    expect(screen.getByText(theme.t('pluginStored'))).toBeVisible();
    if (mode === 'replace') change('Bearer-Token', 'new-write-only-value');
    if (mode === 'clear') await userEvent.click(screen.getByRole('switch', { name: theme.t('pluginClear') }));
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(itemUrl, { enabled: true, available_to: 'admins', connectors: [
        { name: 'wiki', url: 'https://wiki.example/new', enabled: true, policy: 'always_allow',
            ...(mode === 'clear' && { bearer_token: '' }), ...(mode === 'replace' && { bearer_token: 'new-write-only-value' }) },
    ] });
    expect(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' })).toBeVisible();
});

it('retains policy edits and discards a pending token when settings search leaves the editor', async () => {
    await openEditor();
    await tab('Konnektoren');
    await select('Freigabe', 'Immer erlauben');
    change('Bearer-Token', 'pending-value');
    const search = screen.getByRole('searchbox');
    await userEvent.type(search, 'API-Schlüssel');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Jetzt synchronisieren' })).toBeNull());
    await userEvent.clear(search);
    await click('Agenten');
    await screen.findByRole('button', { name: 'Jetzt synchronisieren' });
    await tab('Konnektoren');
    expect(screen.getByLabelText('Bearer-Token')).toHaveValue('');
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(itemUrl, { connectors: [
        { name: 'wiki', url: 'https://wiki.example/new', enabled: false, policy: 'always_allow' },
    ] });
});

it('clears a token-only change on tab exit and after a failed save', async () => {
    await openEditor();
    await tab('Konnektoren');
    change('Bearer-Token', 'first-write-only-value');
    await tab('Skills');
    expect(footer().getByRole('button', { name: 'Einstellungen speichern' })).toBeDisabled();
    await tab('Konnektoren');
    expect(screen.getByLabelText('Bearer-Token')).toHaveValue('');

    change('Bearer-Token', 'second-write-only-value');
    vi.mocked(axios.put).mockRejectedValueOnce({ isAxiosError: true, config: { data: 'second-write-only-value' },
        response: { status: 503, data: { error: 'agent_plugin_secret_unavailable' } } });
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(await screen.findByText(theme.t('pluginSecretError'))).toBeVisible();
    expect(screen.getByLabelText('Bearer-Token')).toHaveValue('');
    expect(footer().getByRole('button', { name: 'Einstellungen speichern' })).toBeDisabled();
});

it('omits unchanged connectors from an availability-only save', async () => {
    await openEditor();
    await select('Verfügbar für', 'Nur Admins');
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(itemUrl, { available_to: 'admins' });
});

it('isolates credentials by endpoint and discards local changes on cancel', async () => {
    detail.connector_settings![0].url = 'https://wiki.example/old';
    await openEditor();
    await tab('Konnektoren');
    expect(screen.queryByText(theme.t('pluginStored'))).toBeNull();
    expect(screen.queryByRole('switch', { name: theme.t('pluginClear') })).toBeNull();
    change('Bearer-Token', 'unsaved');
    await click('Abbrechen');
    expect(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' })).toBeVisible();
    expect(axios.put).not.toHaveBeenCalled();
});

it('returns through the breadcrumb and deletes only after confirmation', async () => {
    await openEditor();
    await userEvent.click(within(screen.getByRole('navigation', { name: 'Navigationspfad' })).getByRole('button'));
    await userEvent.click(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' }));
    await screen.findByRole('button', { name: 'Plugin löschen' });
    modal.showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    vi.mocked(axios.delete).mockImplementation(async () => { catalog = []; return { data: null }; });
    await click('Plugin löschen');
    expect(axios.delete).not.toHaveBeenCalled();
    await click('Plugin löschen');
    await waitFor(() => expect(axios.delete).toHaveBeenCalledExactlyOnceWith(itemUrl));
    expect(await screen.findByText(/Noch keine Plugins/)).toBeVisible();
});

it('creates a private plugin with nightly sync and auto-activation; a failed add forgets the token', async () => {
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Plugin hinzufügen' }));
    change('Name', 'Private');
    change('Repository-URL', detail.repository_url!);
    change('Git-Benutzername (optional)', 'reader');
    change('Repository-Token', 'one-attempt');
    await select('Zeitplan', 'Nächtlich');
    await userEvent.click(screen.getByRole('switch', { name: 'Automatisch aktivieren' }));
    vi.mocked(axios.post).mockRejectedValueOnce({ isAxiosError: true, config: { data: 'one-attempt' },
        response: { status: 422, data: { error: 'agent_plugin_auth_failed' } } });
    await userEvent.click(footer().getByRole('button', { name: 'Plugin hinzufügen' }));
    expect(await screen.findByText(theme.t('pluginAuthFailed'))).toBeVisible();
    const settings = { name: 'Private', repository_url: detail.repository_url, branch: 'main', sync_schedule: 'nightly', auto_activate: true };
    expect(axios.post).toHaveBeenLastCalledWith(adminPluginsUrl, { ...settings, credential: { username: 'reader', token: 'one-attempt' } });
    expect(screen.getByLabelText('Repository-Token')).toHaveValue('');
    vi.mocked(axios.post).mockResolvedValueOnce({ data: { id: detail.id } });
    await userEvent.click(footer().getByRole('button', { name: 'Plugin hinzufügen' }));
    expect(axios.post).toHaveBeenLastCalledWith(adminPluginsUrl, settings);
});

it.each(['keep', 'clear', 'replace'])('updates the branch and schedule with %s repository credential semantics', async mode => {
    detail.has_credential = true;
    await openEditor();
    expect(screen.getByText(theme.t('pluginStored'))).toBeVisible();
    change('Branch', 'stable');
    await select('Zeitplan', 'Nächtlich');
    await userEvent.click(screen.getByRole('switch', { name: 'Automatisch aktivieren' }));
    if (mode === 'replace') change('Repository-Token', 'replacement');
    if (mode === 'clear') await userEvent.click(screen.getByRole('switch', { name: theme.t('pluginClearGitToken') }));
    await userEvent.click(footer().getByRole('button', { name: 'Einstellungen speichern' }));
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(itemUrl, { branch: 'stable', sync_schedule: 'nightly', auto_activate: true,
        ...(mode !== 'keep' && { credential: { token: mode === 'clear' ? '' : 'replacement' } }) });
    expect(modal.showConfirm).not.toHaveBeenCalled();
});

it('forgets a repository token across settings navigation and after a failed save', async () => {
    await openEditor();
    change('Branch', 'stable');
    change('Repository-Token', 'before-leaving');
    const search = screen.getByRole('searchbox');
    await userEvent.type(search, 'API-Schlüssel');
    await waitFor(() => expect(screen.queryByLabelText('Repository-Token')).toBeNull());
    await userEvent.clear(search);
    await click('Agenten');
    expect(await screen.findByLabelText('Repository-Token')).toHaveValue('');
    change('Repository-Token', 'before-failure');
    vi.mocked(axios.put).mockRejectedValueOnce({ isAxiosError: true, config: { data: 'before-failure' },
        response: { status: 503, data: { error: 'agent_plugin_secret_unavailable' } } });
    await click('Einstellungen speichern');
    expect(await screen.findByText(theme.t('pluginSecretError'))).toBeVisible();
    expect(screen.getByLabelText('Repository-Token')).toHaveValue('');
    await click('Einstellungen speichern');
    expect(axios.put).toHaveBeenLastCalledWith(itemUrl, { branch: 'stable' });
});

it('confirms moving repositories before saving and never transfers credentials or connector settings', async () => {
    await openEditor();
    change('Repository-Token', 'original-source');
    await tab('Konnektoren');
    await select('Freigabe', 'Immer erlauben');
    change('Bearer-Token', 'original-endpoint');
    change('Repository-URL', 'https://git.example/other');
    expect(screen.getByLabelText('Repository-Token')).toBeDisabled();
    modal.showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    await click('Einstellungen speichern');
    expect(modal.showConfirm).toHaveBeenLastCalledWith(theme.t('pluginMoveWarning'), theme.t('pluginMoveTitle'), expect.objectContaining({ tone: 'destructive' }));
    expect(axios.put).not.toHaveBeenCalled();
    await click('Einstellungen speichern');
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(itemUrl, { repository_url: 'https://git.example/other' });
});

it('shows the webhook secret only on creation or rotation and confirms disabling it', async () => {
    vi.mocked(axios.post).mockImplementation(async () => {
        detail.webhook_enabled = true;
        return { data: { secret: 'first-secret' } };
    });
    await openEditor();
    await click('Webhook aktivieren');
    expect(await screen.findByLabelText('Webhook-Geheimnis')).toHaveValue('first-secret');
    expect(screen.getByText(theme.t('pluginWebhookOnce'))).toBeVisible();
    expect(screen.getByLabelText('Webhook-URL')).toHaveValue(window.location.origin + detail.webhook_path);
    expect(screen.getByText(/X-Gitlab-Token/)).toBeVisible();
    expect(screen.getByText(/X-Hub-Signature-256/)).toBeVisible();
    expect(axios.post).toHaveBeenCalledExactlyOnceWith(itemUrl + '/webhook-secret');
    await click('Fertig');
    await userEvent.click(await screen.findByRole('button', { name: 'Bearbeiten · Studienhilfe' }));
    await screen.findByRole('button', { name: 'Geheimnis ersetzen' });
    expect(screen.queryByLabelText('Webhook-Geheimnis')).toBeNull();
    vi.mocked(axios.post).mockResolvedValueOnce({ data: { secret: 'rotated-secret' } });
    await click('Geheimnis ersetzen');
    expect(await screen.findByLabelText('Webhook-Geheimnis')).toHaveValue('rotated-secret');
    expect(axios.post).toHaveBeenLastCalledWith(itemUrl + '/webhook-secret');
    modal.showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    await click('Webhook deaktivieren');
    expect(axios.delete).not.toHaveBeenCalled();
    await click('Webhook deaktivieren');
    expect(axios.delete).toHaveBeenCalledExactlyOnceWith(itemUrl + '/webhook-secret');
    expect(await screen.findByRole('button', { name: 'Webhook aktivieren' })).toBeVisible();
    expect(screen.queryByLabelText('Webhook-Geheimnis')).toBeNull();
});

it('shows a failed sync independently of an outstanding draft in the catalog and editor', async () => {
    Object.assign(detail, { newest_commit: next, state: 'draft', draft: snapshot, last_sync_trigger: 'webhook',
        last_sync_status: 'failed', last_sync_error: 'agent_plugin_queue_unavailable', last_sync_at: '2026-12-07T06:00:00Z' });
    open();
    expect(await screen.findByText('Prüfung ausstehend')).toBeVisible();
    expect(screen.getByText('Sync fehlgeschlagen')).toBeVisible();
    await click('Bearbeiten · Studienhilfe');
    expect(await screen.findByText(/Webhook · Fehlgeschlagen/)).toBeVisible();
    expect(screen.getByText(theme.t('pluginQueueUnavailable'))).toBeVisible();
});

it('refreshes the last sync after a failed manual fetch', async () => {
    await openEditor();
    vi.mocked(axios.post).mockImplementationOnce(async () => {
        Object.assign(detail, { last_sync_trigger: 'manual', last_sync_status: 'failed',
            last_sync_error: 'agent_plugin_repository_not_found', last_sync_at: '2026-12-07T06:00:00Z' });
        throw { isAxiosError: true, response: { status: 422, data: { error: detail.last_sync_error } } };
    });
    await click('Jetzt synchronisieren');
    expect(await screen.findByText(/Manuell · Fehlgeschlagen/)).toBeVisible();
    expect(screen.getByText(theme.t('pluginRepoMissing'))).toBeVisible();
});
