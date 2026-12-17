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
    expect(screen.getByText('code_exec, kb_search, memory_read')).toBeVisible();
    expect(screen.getByText('Nicht verfügbar')).toBeVisible();
    expect(screen.getByText('Verfügbar mit angehängtem Thema')).toBeVisible();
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
