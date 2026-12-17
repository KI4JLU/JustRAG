import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { translations } from '../../i18n/translations';
import { AdminHarness } from '../../test/AdminHarness';
import AdminUI from './AdminUI';
import type { AdminAgent } from './agentSettings';

vi.mock('axios', async importOriginal => {
    const { default: actual } = await importOriginal<typeof import('axios')>();
    return { default: { get: vi.fn(), put: vi.fn(), post: vi.fn(), isAxiosError: actual.isAxiosError } };
});
const theme = { t: (key: string) => translations[key as keyof typeof translations]?.de ?? key };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = { success: vi.fn(), error: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
const modal = { showConfirm: vi.fn() };
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modal }));

const agent: AdminAgent = {
    id: 'atlas',
    settings: { name: 'Beratung', description: 'Für Fragen', max_steps: 20, availability: 'off' },
    defaults: { name: 'Atlas Agent', description: 'Ein Assistent', max_steps: null, availability: 'all' },
    model: 'active-answer-model', tools: ['code_exec', 'kb_search', 'memory_read'],
    code_exec_available: false, kb_tools_available: true,
};

const save = () => within(document.querySelector<HTMLElement>('[data-slot="settings-dialog-footer"]')!)
    .getByRole('button', { name: 'Einstellungen speichern' });
const name = () => screen.getByRole('textbox', { name: 'Name' });
const description = () => screen.getByRole('textbox', { name: 'Beschreibung' });
const steps = () => screen.getByRole('textbox', { name: 'Schrittlimit pro Chat' });
const gate = () => screen.getByRole('switch', { name: 'Agenten-Chat aktivieren' });
const approval = () => screen.getByRole('switch', { name: '„In diesem Chat erlauben“ anbieten' });
const configUrl = expect.stringMatching(/\/api\/site-config$/);
const updateUrl = expect.stringMatching(/\/api\/admin\/agents\/atlas$/);
const edit = (field: HTMLElement, value: string) => fireEvent.change(field, { target: { value } });
const editAgent = async () => userEvent.click(await screen.findByRole('button', { name: /bearbeiten$/ }));
const open = async (role = 'superadmin') => {
    const view = render(<AdminHarness section="agents" userRole={role} />);
    await editAgent();
    return view;
};

function responses(config: Record<string, string>, item = agent) {
    vi.mocked(axios.get).mockImplementation(async url => {
        if (url.endsWith('/site-config')) return { data: config };
        if (url.endsWith('/admin/agents')) return { data: [{ ...item, id: 'another' }, item] };
        return { data: [] };
    });
}

const discoveryChanged = vi.fn();
afterEach(() => window.removeEventListener('justrag:agents-changed', discoveryChanged));
beforeEach(() => {
    window.addEventListener('justrag:agents-changed', discoveryChanged);
    vi.resetAllMocks();
    responses({ agent_chat_enabled: 'true' });
    vi.mocked(axios.put).mockImplementation(async (_url, data) => ({ data }));
    vi.mocked(axios.post).mockResolvedValue({ data: {} });
    Element.prototype.scrollIntoView = vi.fn();
});

it('loads the main agent even when its availability is off and displays its runtime capabilities', async () => {
    const view = render(<AdminHarness section="agents" userRole="superadmin" />);
    expect(view.baseElement.querySelector('[aria-busy="true"]')).toBeInTheDocument();
    // The list shows the agent as one row: name, description, model and limit, availability.
    expect(await screen.findByText('Beratung')).toBeVisible();
    expect(screen.getByText('Für Fragen')).toBeVisible();
    expect(screen.getByText(/^active-answer-model · max\. 20 Schritte/)).toBeVisible();
    expect(screen.getByText('Aus')).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Beratung bearbeiten' }));
    expect(await screen.findByDisplayValue('Beratung')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Verfügbar für' })).toHaveTextContent('Aus');
    expect(screen.getByText('active-answer-model')).toBeVisible();
    // An older server without tool levels shows no tool section.
    expect(screen.queryByText('Lesende Werkzeuge')).toBeNull();
    expect(save()).toBeDisabled();
});

it.each(['admin', 'superadmin'])('saves all four fields from the footer as %s and displays the normalized response', async role => {
    await open(role);
    await screen.findByDisplayValue('Beratung');
    const unicodeName = '🌱'.repeat(100);
    const unicodeDescription = '🌍'.repeat(1000);
    edit(name(), ' ' + unicodeName);
    edit(description(), unicodeDescription);
    edit(steps(), '1000');
    fireEvent.keyDown(screen.getByRole('combobox', { name: 'Verfügbar für' }), { key: 'ArrowDown' });
    await userEvent.click(screen.getByRole('option', { name: 'Nur Admins' }));
    expect(axios.put).not.toHaveBeenCalled();
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, {
        name: unicodeName, description: unicodeDescription, max_steps: 1000, availability: 'admins',
    });
    expect(discoveryChanged).toHaveBeenCalledOnce();
    expect(name()).toHaveValue(unicodeName);
    expect(save()).toBeDisabled();
    expect(axios.post).not.toHaveBeenCalled();
});

it('marks invalid fields, focuses the first error and keeps all edits local', async () => {
    await open();
    await screen.findByDisplayValue('Beratung');
    edit(name(), ' ');
    edit(description(), '🌱'.repeat(1001));
    edit(steps(), '1.5');
    await userEvent.click(save());
    expect(name()).toHaveFocus();
    for (const field of [name(), description(), steps()]) expect(field).toHaveAttribute('aria-invalid', 'true');
    edit(description(), '');
    edit(name(), 'a'.repeat(101));
    for (const value of ['0', '1001', '-1', 'abc']) {
        edit(steps(), value);
        await userEvent.click(save());
        expect(steps()).toHaveAccessibleDescription(theme.t('admAgentStepsError'));
        expect(name()).toHaveAttribute('aria-invalid', 'true');
    }
    expect(axios.put).not.toHaveBeenCalled();
    expect(axios.post).not.toHaveBeenCalled();
});

it.each(['admin', 'superadmin'])('stages the server defaults for %s until Save', async role => {
    await open(role);
    await screen.findByDisplayValue('Beratung');
    await userEvent.click(screen.getByRole('button', { name: 'Agenten-Standardwerte wiederherstellen' }));
    expect(name()).toHaveValue(agent.defaults.name);
    expect(steps()).toHaveValue('');
    expect(steps()).toHaveAttribute('placeholder', 'Kein Schrittlimit');
    expect(axios.put).not.toHaveBeenCalled();
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, agent.defaults);
    expect(save()).toBeDisabled();
    expect(axios.post).not.toHaveBeenCalled();
});

it('shows both saved global switches as read-only to an admin when chat is off', async () => {
    responses({ agent_chat_enabled: 'false', agent_chat_allow_chat_approval: 'true' });
    await open('admin');
    expect(await screen.findByText(theme.t('admAgentChatOff'))).toBeVisible();
    expect(screen.getByText(theme.t('admAgentSwitchPermission'))).toBeVisible();
    for (const control of [gate(), approval()]) {
        expect(control).toBeDisabled();
        expect(control).toHaveAccessibleDescription(/Nur Superadmins/);
        await userEvent.click(control);
    }
    expect(gate()).not.toBeChecked();
    expect(approval()).toBeChecked();
    expect(save()).toBeDisabled();
    expect(screen.queryByRole('button', { name: theme.t('admAgentRestore') })).toBeNull();
    expect(axios.get).not.toHaveBeenCalledWith(expect.stringMatching(/\/admin\/agents$/), expect.anything());
    expect(axios.post).not.toHaveBeenCalled();
});

it('excludes staged global changes from an admin save if permissions change in an open dialog', async () => {
    const view = await open();
    await screen.findByDisplayValue('Beratung');
    await userEvent.click(approval());
    expect(save()).toBeEnabled();

    view.rerender(<AdminHarness section="agents" userRole="admin" />);
    expect(approval()).toBeChecked();
    expect(approval()).toBeDisabled();
    expect(gate()).toBeDisabled();
    expect(save()).toBeDisabled();

    edit(name(), 'Neu');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, { ...agent.settings, name: 'Neu' });
    expect(axios.post).not.toHaveBeenCalled();
    expect(save()).toBeDisabled();
});

it('keeps the gated endpoint idle until enabled, and saves only the two edited flags', async () => {
    responses({ unrelated: 'keep' }, { ...agent, model: '' });
    await open();
    expect(await screen.findByText('Der Agenten-Chat ist ausgeschaltet und für niemanden sichtbar.')).toBeVisible();
    expect(gate()).not.toBeChecked();
    expect(approval()).toBeChecked();
    await userEvent.click(gate());
    await userEvent.click(approval());
    expect(axios.get).not.toHaveBeenCalledWith(expect.stringMatching(/\/admin\/agents$/), expect.anything());
    expect(axios.get).not.toHaveBeenCalledWith(expect.stringMatching(/\/admin\/agents$/));
    expect(axios.post).not.toHaveBeenCalled();
    await userEvent.click(save());
    expect(await screen.findByText('Kein aktiver Anbieter')).toBeVisible();
    expect(discoveryChanged).toHaveBeenCalledOnce();
    expect(axios.post).toHaveBeenCalledExactlyOnceWith(configUrl, {
        configs: { agent_chat_enabled: 'true', agent_chat_allow_chat_approval: 'false' },
    });
    expect(axios.put).not.toHaveBeenCalled();
});

it('refreshes discovery once for a combined save and skips approval-only changes or failed writes', async () => {
    await open();
    await screen.findByDisplayValue('Beratung');
    await userEvent.click(approval());
    await userEvent.click(save());
    expect(axios.post).toHaveBeenCalledWith(configUrl, { configs: { agent_chat_allow_chat_approval: 'false' } });
    expect(discoveryChanged).not.toHaveBeenCalled();

    await userEvent.click(gate());
    vi.mocked(axios.post).mockRejectedValueOnce(new Error('offline'));
    await userEvent.click(save());
    expect(discoveryChanged).not.toHaveBeenCalled();

    edit(name(), 'Neu');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledWith(updateUrl, expect.objectContaining({ name: 'Neu' }));
    expect(axios.post).toHaveBeenLastCalledWith(configUrl, { configs: { agent_chat_enabled: 'false' } });
    expect(discoveryChanged).toHaveBeenCalledOnce();
});

it('retains the unsaved switch when disabling fails after a successful agent save', async () => {
    await open();
    await screen.findByDisplayValue('Beratung');
    edit(steps(), '1');
    await userEvent.click(gate());
    vi.mocked(axios.post).mockRejectedValueOnce(new Error('offline'));
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledBefore(vi.mocked(axios.post));
    expect(discoveryChanged).toHaveBeenCalledOnce();
    expect(steps()).toHaveValue('1');
    await userEvent.click(save());
    expect(discoveryChanged).toHaveBeenCalledTimes(2);
    expect(axios.put).toHaveBeenCalledTimes(1);
    expect(axios.post).toHaveBeenLastCalledWith(configUrl, { configs: { agent_chat_enabled: 'false' } });
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
    expect(save()).toBeDisabled();
});

it('maps a server validation error and keeps the draft for correction', async () => {
    vi.mocked(axios.put).mockRejectedValueOnce({
        isAxiosError: true, response: { status: 400, data: { error: 'invalid_agent_settings' } },
    });
    await open();
    await screen.findByDisplayValue('Beratung');
    edit(name(), 'Neu');
    await userEvent.click(save());
    expect(toast.error).toHaveBeenCalledWith(theme.t('errorInvalidAgentSettings'));
    expect(discoveryChanged).not.toHaveBeenCalled();
    expect(name()).toHaveValue('Neu');
    expect(save()).toBeEnabled();
});

it('retains the unsaved draft while dialog search shows another section', async () => {
    await open();
    await screen.findByDisplayValue('Beratung');
    edit(name(), 'Entwurf');
    const search = screen.getByRole('searchbox');
    await userEvent.type(search, 'API-Schlüssel');
    await waitFor(() => expect(screen.queryByDisplayValue('Entwurf')).toBeNull());
    await userEvent.clear(search);
    await userEvent.click(screen.getByRole('button', { name: 'Agenten' }));
    expect(name()).toHaveValue('Entwurf');
    expect(save()).toBeEnabled();
    expect(axios.put).not.toHaveBeenCalled();
});

it('asks before closing with unsaved edits', async () => {
    const onOpenChange = vi.fn();
    render(<AdminUI open onOpenChange={onOpenChange} section="agents" onSectionChange={vi.fn()}
        user={{ id: '1', username: 'admin', role: 'superadmin' }} />);
    await editAgent();
    await screen.findByDisplayValue('Beratung');
    edit(name(), 'Entwurf');
    modal.showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    const close = screen.getByRole('button', { name: 'Schließen' });
    await userEvent.click(close);
    expect(name()).toHaveValue('Entwurf');
    expect(onOpenChange).not.toHaveBeenCalled();
    await userEvent.click(close);
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(axios.put).not.toHaveBeenCalled();
});

it('retries a failed agent load while keeping a staged approval change', async () => {
    // Fail the first read of the agent, whatever else the section loads beside it.
    let failed = false;
    vi.mocked(axios.get).mockImplementation(async url => {
        if (url.endsWith('/site-config')) return { data: { agent_chat_enabled: 'true' } };
        if (url.endsWith('/admin/agents')) {
            if (!failed) { failed = true; throw new TypeError('network'); }
            return { data: [agent] };
        }
        return { data: [] };
    });
    await open();
    expect(await screen.findByText(theme.t('errorServiceUnavailable'))).toBeVisible();
    await userEvent.click(approval());
    await userEvent.click(screen.getByRole('button', { name: theme.t('refresh') }));
    await screen.findByDisplayValue('Beratung');
    expect(approval()).not.toBeChecked();
    expect(save()).toBeEnabled();
});

const web = { search_max_uses: 5, fetch_max_uses: 5, allowed_domains: [], blocked_domains: [], location: { city: '', region: '', country: '' } };
const toolAgent: AdminAgent = {
    ...agent,
    settings: { ...agent.settings, tools: { kb_search: 'allow', web_search: 'ask_chat', code_exec: 'ask_chat' }, web },
    defaults: { ...agent.defaults, tools: { kb_search: 'allow', web_search: 'ask_chat', code_exec: 'ask_chat' }, web },
    tool_status: [
        { name: 'kb_search', group: 'read', level: 'allow', default: 'allow', available: true, condition: 'needs_topic' },
        { name: 'web_search', group: 'read', level: 'ask_chat', default: 'ask_chat', available: false, reason: 'web_search_not_configured' },
        { name: 'code_exec', group: 'act', level: 'ask_chat', default: 'ask_chat', available: false, reason: 'sandbox_unavailable' },
    ],
};
const choose = async (label: string, option: string) => {
    fireEvent.keyDown(screen.getByRole('combobox', { name: label }), { key: 'ArrowDown' });
    await userEvent.click(await screen.findByRole('option', { name: option }));
};

it('shows each tool with its level and the reason it cannot run, and saves levels and web options', async () => {
    responses({ agent_chat_enabled: 'true' }, toolAgent);
    await open();
    await screen.findByDisplayValue('Beratung');
    expect(screen.getByText('Lesende Werkzeuge')).toBeVisible();
    expect(screen.getByText('Nur in Chats mit angehängtem Thema.')).toBeVisible();
    expect(screen.getByText('Nicht verfügbar: API-Schlüssel oder Suchmaschinen-ID fehlt (Suche).')).toBeVisible();
    expect(screen.getByRole('combobox', { name: 'Im Web suchen' })).toHaveTextContent('Pro Chat fragen');
    // The read group mixes levels; setting the group sets every row of it.
    expect(screen.getByRole('combobox', { name: 'Alle Lesende Werkzeuge' })).toHaveTextContent('Unterschiedlich');
    await choose('Alle Lesende Werkzeuge', 'Immer fragen');
    expect(screen.getByRole('combobox', { name: 'Im Thema suchen' })).toHaveTextContent('Immer fragen');
    await choose('Python ausführen', 'Blockiert');
    expect(screen.getByText('Blockiert: der Agent bekommt dieses Werkzeug nicht.')).toBeVisible();
    edit(screen.getByRole('textbox', { name: 'Websuchen pro Antwort' }), '3');
    await choose('Domains', 'Nur diese Domains');
    edit(screen.getByRole('textbox', { name: 'Domainliste' }), 'Uni-Giessen.de\n\n');
    edit(screen.getByRole('textbox', { name: 'Land' }), 'de');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, expect.objectContaining({
        tools: { kb_search: 'ask', web_search: 'ask', code_exec: 'block' },
        web: { ...web, search_max_uses: 3, allowed_domains: ['uni-giessen.de'], location: { city: '', region: '', country: 'DE' } },
    }));
});

it('offers only allow and block for asking the user, also through its group', async () => {
    const tools = { ...toolAgent.settings.tools, AskUserQuestion: 'allow' as const };
    responses({ agent_chat_enabled: 'true' }, { ...toolAgent, settings: { ...toolAgent.settings, tools }, tool_status: [...toolAgent.tool_status!,
        { name: 'AskUserQuestion', group: 'act', level: 'allow', default: 'allow', levels: ['allow', 'block'], available: true }] });
    await open();
    await screen.findByDisplayValue('Beratung');
    const group = `Alle ${theme.t('admAgentToolsAct')}`;
    expect(screen.getByRole('combobox', { name: group })).toHaveTextContent('Pro Chat fragen');
    fireEvent.keyDown(screen.getByRole('combobox', { name: 'Rückfragen stellen' }), { key: 'ArrowDown' });
    expect((await screen.findAllByRole('option')).map(o => o.textContent)).toEqual([theme.t('admAgentLevelAllow'), theme.t('admAgentLevelBlock')]);
    await userEvent.keyboard('{Escape}');
    await choose(group, 'Immer fragen');
    expect(screen.getByRole('combobox', { name: group })).toHaveTextContent('Immer fragen');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, expect.objectContaining({
        tools: { kb_search: 'allow', web_search: 'ask_chat', code_exec: 'ask', AskUserQuestion: 'allow' } }));
});

it('refuses invalid web options before saving', async () => {
    responses({ agent_chat_enabled: 'true' }, toolAgent);
    await open();
    await screen.findByDisplayValue('Beratung');
    edit(screen.getByRole('textbox', { name: 'Websuchen pro Antwort' }), '21');
    await choose('Domains', 'Alle außer diesen');
    edit(screen.getByRole('textbox', { name: 'Domainliste' }), 'https://x.de/path');
    edit(screen.getByRole('textbox', { name: 'Land' }), 'Deutschland');
    await userEvent.click(save());
    expect(axios.put).not.toHaveBeenCalled();
    expect(screen.getByRole('textbox', { name: 'Websuchen pro Antwort' })).toHaveFocus();
    for (const field of ['Websuchen pro Antwort', 'Domainliste', 'Land']) {
        expect(screen.getByRole('textbox', { name: field })).toHaveAttribute('aria-invalid', 'true');
    }
});

it('needs a domain for a domain list and keeps unreadable web options off on an unrelated save', async () => {
    responses({ agent_chat_enabled: 'true' }, { ...toolAgent, web_invalid: true });
    // The server answers a save with the full settings, web defaults included.
    vi.mocked(axios.put).mockImplementation(async (_url, data) => ({ data: { ...toolAgent.settings, ...(data as object) } }));
    await open();
    await screen.findByDisplayValue('Beratung');
    expect(screen.getByText(translations.admAgentWebInvalid.de)).toBeVisible();
    edit(name(), 'Neu');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledExactlyOnceWith(updateUrl, expect.not.objectContaining({ web: expect.anything() }));
    await choose('Domains', 'Nur diese Domains');
    await userEvent.click(save());
    expect(axios.put).toHaveBeenCalledOnce();
    expect(screen.getByRole('textbox', { name: 'Domainliste' })).toHaveAttribute('aria-invalid', 'true');
    for (const bad of ['a..de', '-x.de']) {
        edit(screen.getByRole('textbox', { name: 'Domainliste' }), bad);
        await userEvent.click(save());
        expect(axios.put).toHaveBeenCalledOnce();
    }
});
