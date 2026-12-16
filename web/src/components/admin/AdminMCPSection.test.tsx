import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { translations } from '../../i18n/translations';
import AdminUI from './AdminUI';
import { AdminHarness } from '../../test/AdminHarness';

vi.mock('axios', () => ({ default: { get: vi.fn(), post: vi.fn() } }));
const theme = { t: (key: string) => translations[key as keyof typeof translations]?.de ?? key };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = { success: vi.fn(), error: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
const modal = { showConfirm: vi.fn() };
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modal }));

const masked = { name: 'Katalog', url: 'https://catalog.example/mcp', headers: { Authorization: '********' } };
const initial = { unrelated: 'keep', mcp_servers: JSON.stringify([masked]), chat_code_exec_enabled: '1' };
const status = {
    builtins: [{ name: 'kb_search' }, { name: 'code_exec' }],
    servers: [{ ...masked, reachable: true, tools: [{ name: 'catalog_search' }] }],
    server_spec: [masked],
};
const footer = () => within(document.querySelector<HTMLElement>('[data-slot="settings-dialog-footer"]')!);
const save = () => footer().getByRole('button', { name: 'Einstellungen speichern' });
const add = () => screen.getByRole('button', { name: 'Server hinzufügen' });
const renderTools = () => render(<AdminHarness section="mcp" userRole="superadmin" />);

async function stageBearer() {
    await userEvent.click(add());
    await userEvent.type(screen.getByLabelText('Servername'), 'Wetter');
    await userEvent.type(screen.getByLabelText('Server-URL'), 'https://weather.example/mcp');
    fireEvent.keyDown(screen.getByRole('combobox', { name: 'Authentifizierung' }), { key: 'ArrowDown' });
    await userEvent.click(screen.getByRole('option', { name: 'Bearer-Token' }));
    await userEvent.type(screen.getByLabelText('Token'), 'example-token');
    await userEvent.click(add());
}

beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(axios.get).mockImplementation(async url => ({ data: url.endsWith('/mcp/status') ? status : url.endsWith('/site-config') ? initial : [] }));
    Element.prototype.scrollIntoView = vi.fn();
});

describe('MCP settings', () => {
    it('shows the live registry and writes only the edited switches', async () => {
        renderTools();
        // The internal tools are folded until asked for.
        const show = await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        expect(show).toHaveAttribute('aria-expanded', 'false');
        expect(screen.queryByText('kb_search')).not.toBeInTheDocument();
        fireEvent.click(show);
        expect(screen.getByText('kb_search')).toBeVisible();
        const code = screen.getByRole('switch', { name: 'Code-Ausführung (code_exec)' });
        expect(code).toHaveAttribute('aria-checked', 'true');
        await userEvent.click(code);
        await userEvent.click(screen.getByRole('switch', { name: /chat_use_mcp_tools/ }));
        await userEvent.click(screen.getByRole('button', { name: 'Werkzeuge von Katalog anzeigen' }));
        expect(screen.getByText('catalog_search')).toBeInTheDocument();
        vi.mocked(axios.post).mockResolvedValue({ data: { chat_use_mcp_tools: 'true', chat_code_exec_enabled: 'false' } });
        await userEvent.click(save());
        expect(axios.post).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/api\/site-config$/),
            { configs: { chat_use_mcp_tools: 'true', chat_code_exec_enabled: 'false' } });
    });

    it('stages a bearer server, preserves masked headers, then saves and probes', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await stageBearer();
        expect(screen.getByText('Wetter')).toBeInTheDocument();
        expect(axios.post).not.toHaveBeenCalled();

        const weather = { name: 'Wetter', url: 'https://weather.example/mcp', headers: { Authorization: 'Bearer example-token' } };
        const maskedWeather = { ...weather, headers: masked.headers };
        const search = screen.getByRole('searchbox');
        fireEvent.change(search, { target: { value: 'mcp_servers' } });
        const editor = await screen.findByRole('textbox', { name: /Als JSON bearbeiten/ });
        expect(editor).toHaveValue(JSON.stringify([masked, maskedWeather], null, 2));
        // A hand edit to a different header leaves both kinds of mask intact.
        const editedCatalog = { ...masked, headers: { ...masked.headers, 'X-Region': 'de' } };
        fireEvent.change(editor, { target: { value: JSON.stringify([editedCatalog, maskedWeather]) } });
        await userEvent.clear(search);
        const maskedCatalog = { ...editedCatalog, headers: { ...masked.headers, 'X-Region': '********' } };
        vi.mocked(axios.post).mockResolvedValueOnce({ data: { mcp_servers: JSON.stringify([maskedCatalog, maskedWeather]) } })
            .mockResolvedValueOnce({ data: { ...status, servers: [...status.servers, { ...maskedWeather, reachable: false, error: 'Timeout' }] } });
        await userEvent.click(save());
        expect(axios.post).toHaveBeenNthCalledWith(1, expect.stringMatching(/\/api\/site-config$/), {
            configs: { mcp_servers: JSON.stringify([editedCatalog, weather], null, 2) },
        });
        expect(axios.post).toHaveBeenNthCalledWith(2, expect.stringMatching(/\/api\/admin\/mcp\/reload$/),
            undefined, { signal: expect.any(AbortSignal) });
        expect(screen.getByText('Timeout')).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: /Als JSON bearbeiten/ }));
        expect(screen.getByRole('textbox', { name: /Als JSON bearbeiten/ })).toHaveValue(JSON.stringify([maskedCatalog, maskedWeather]));
    });

    it('leaves a masked value for the backend when a hand edit changes the destination', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await stageBearer();
        await userEvent.click(screen.getByRole('button', { name: /Als JSON bearbeiten/ }));
        const editor = screen.getByRole('textbox', { name: /Als JSON bearbeiten/ });
        const moved = { name: 'Wetter', url: 'https://other.example/mcp', headers: masked.headers };
        const raw = JSON.stringify([masked, moved]);
        fireEvent.change(editor, { target: { value: raw } });
        vi.mocked(axios.post).mockResolvedValueOnce({ data: { mcp_servers: raw } }).mockResolvedValueOnce({ data: status });
        await userEvent.click(save());
        expect(axios.post).toHaveBeenNthCalledWith(1, expect.stringMatching(/\/api\/site-config$/), {
            configs: { mcp_servers: raw },
        });
    });

    it('adds a server without credentials and leaves a cancelled draft out of the list', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await userEvent.click(add());
        await userEvent.type(screen.getByLabelText('Servername'), 'Entwurf');
        await userEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
        await userEvent.click(add());
        expect(screen.getByLabelText('Servername')).toHaveValue('');
        await userEvent.type(screen.getByLabelText('Servername'), 'Dokumente');
        await userEvent.type(screen.getByLabelText('Server-URL'), 'https://docs.example/mcp');
        await userEvent.click(add());
        await userEvent.click(screen.getByRole('button', { name: /Als JSON bearbeiten/ }));
        expect(screen.getByRole('textbox', { name: /Als JSON bearbeiten/ })).toHaveValue(JSON.stringify([
            masked, { name: 'Dokumente', url: 'https://docs.example/mcp' },
        ], null, 2));
        expect(axios.post).not.toHaveBeenCalled();
    });

    it('removes a server from its menu and saves the list without it', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await userEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen für Katalog' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Server entfernen' }));
        expect(screen.queryByText('Katalog')).toBeNull();
        vi.mocked(axios.post).mockResolvedValueOnce({ data: { mcp_servers: '[]' } }).mockResolvedValueOnce({ data: { ...status, servers: [], server_spec: [] } });
        await userEvent.click(save());
        expect(axios.post).toHaveBeenNthCalledWith(1, expect.stringMatching(/\/api\/site-config$/), { configs: { mcp_servers: '[]' } });
    });

    it('retains staged edits through section and search navigation until saved', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        const code = () => screen.getByRole('switch', { name: /code_exec/ });
        const registry = () => screen.getByRole('switch', { name: /chat_use_mcp_tools/ });
        await userEvent.click(code());
        await userEvent.click(registry());
        await stageBearer();
        await userEvent.click(screen.getByRole('button', { name: 'Agenten' }));
        expect(screen.queryByText('Wetter')).toBeNull();
        const close = screen.getByRole('button', { name: 'Schließen' });
        modal.showConfirm.mockResolvedValue(false);
        await userEvent.click(close);
        expect(modal.showConfirm).toHaveBeenCalledOnce();

        const search = screen.getByRole('searchbox');
        fireEvent.change(search, { target: { value: 'mcp_servers' } });
        const editor = await screen.findByRole('textbox', { name: /Als JSON bearbeiten/ });
        const staged = { name: 'Wetter', url: 'https://weather.example/mcp', headers: masked.headers };
        expect(editor).toHaveValue(JSON.stringify([masked, staged], null, 2));
        expect(code()).not.toBeChecked();
        expect(registry()).toBeChecked();
        await userEvent.clear(search);
        await userEvent.click(screen.getByRole('button', { name: 'Werkzeuge (MCP)' }));
        vi.mocked(axios.post).mockResolvedValueOnce({ data: {
            mcp_servers: JSON.stringify([masked, staged]), chat_use_mcp_tools: 'true', chat_code_exec_enabled: 'false',
        } }).mockResolvedValueOnce({ data: status });
        await userEvent.click(save());
        expect(axios.post).toHaveBeenNthCalledWith(1, expect.stringMatching(/\/api\/site-config$/), {
            configs: {
                mcp_servers: JSON.stringify([masked, { ...staged, headers: { Authorization: 'Bearer example-token' } }], null, 2),
                chat_use_mcp_tools: 'true', chat_code_exec_enabled: 'false',
            },
        });
        await userEvent.click(close);
        expect(modal.showConfirm).toHaveBeenCalledOnce();
    });

    it('asks before discarding an unfinished form and accepts the discard', async () => {
        const onOpenChange = vi.fn();
        render(<AdminUI open onOpenChange={onOpenChange} section="mcp" onSectionChange={vi.fn()}
            user={{ id: '1', username: 'admin', role: 'superadmin' }} />);
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await userEvent.click(add());
        await userEvent.type(screen.getByLabelText('Servername'), 'Entwurf');
        const close = screen.getByRole('button', { name: 'Schließen' });
        modal.showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
        await userEvent.click(close);
        expect(screen.getByLabelText('Servername')).toHaveValue('Entwurf');
        expect(onOpenChange).not.toHaveBeenCalled();
        await userEvent.click(close);
        expect(onOpenChange).toHaveBeenCalledWith(false);
        expect(axios.post).not.toHaveBeenCalled();
    });

    it('clears the guard when toggles return to their original values', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        for (const toggle of screen.getAllByRole('switch')) {
            await userEvent.click(toggle);
            await userEvent.click(toggle);
        }
        await userEvent.click(screen.getByRole('button', { name: 'Schließen' }));
        expect(modal.showConfirm).not.toHaveBeenCalled();
    });

    it('blocks malformed drafts and retries a failed probe without writing settings', async () => {
        renderTools();
        await screen.findByRole('button', { name: 'Werkzeuge anzeigen' });
        await userEvent.click(screen.getByRole('button', { name: /Als JSON bearbeiten/ }));
        fireEvent.change(screen.getByRole('textbox', { name: /Als JSON bearbeiten/ }), { target: { value: '{' } });
        expect(save()).toBeDisabled();
        expect(add()).toBeDisabled();
        expect(screen.getByText('Gib ein gültiges JSON-Array ein.')).toBeInTheDocument();
        const check = () => screen.getByRole('button', { name: 'Status prüfen' });
        vi.mocked(axios.post).mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ data: status });
        await userEvent.click(check());
        expect(await screen.findByText(/Der Serverstatus konnte nicht geladen werden/)).toBeInTheDocument();
        await userEvent.click(check());
        await waitFor(() => expect(screen.queryByText(/Der Serverstatus konnte nicht geladen werden/)).toBeNull());
        expect(screen.getByRole('textbox', { name: /Als JSON bearbeiten/ })).toHaveValue('{');
        expect(vi.mocked(axios.post).mock.calls.every(([url]) => url.endsWith('/mcp/reload'))).toBe(true);
    });
});
