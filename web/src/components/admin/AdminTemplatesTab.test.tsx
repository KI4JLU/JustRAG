import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import AdminTemplatesTab from './AdminTemplatesTab';
import { translations } from '../../i18n/translations';
import type { RoleTemplate } from './roleTemplatesApi';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

const tMock = (key: string) => {
    const entry = translations[key as keyof typeof translations];
    return entry ? entry.en : key;
};
const themeMock = { t: tMock, language: 'en' };
const toastMock = { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() };
const modalMock = { showPrompt: vi.fn(), showConfirm: vi.fn(async () => true) };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modalMock }));
// ColorField is newer than the pinned DS the tests resolve.
vi.mock('@ki4jlu/design-system', async (importOriginal) => ({
    ...await importOriginal<typeof import('@ki4jlu/design-system')>(),
    ColorField: ({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) => (
        // eslint-disable-next-line design-system/no-raw-ui-elements -- a test stand-in for the DS ColorField
        <input aria-label={label} value={value} onChange={e => onChange(e.target.value)} />
    ),
}));

const role = (patch: Partial<RoleTemplate>): RoleTemplate => ({
    id: 'r', icon: 'sparkles', isDefault: false, enabled: true, usedBy: 0,
    name: { de: 'Rolle', en: '' }, description: { de: '', en: '' }, prompt: { de: 'P', en: '' },
    cover: { from: '#112233', to: '#445566' }, start: null, rules: null, ...patch,
});

// The behavior catalog in the admin's language: its rule groups are what a template's rules switch.
const catalog = {
    language: 'en',
    roles: [],
    ruleGroups: [{
        id: 'style', title: 'Style', rules: [
            { id: 'short', label: 'Short', description: '', text: 'Answer briefly.', defaultOn: true },
            { id: 'plain', label: 'Plain', description: '', text: 'Use plain language.', defaultOn: false },
        ],
    }],
    rulesHeading: 'Rules:',
    limits: { promptMax: 8000, roleNameMax: 80, ruleMax: 300, customRolesMax: 20, customRulesMax: 20 },
    names: { assistant: 'JLU RAG', institution: 'JLU', system: 'RAG' },
};

// The rules editor keeps its open groups per browser; each test starts with
// none stored, so one test's open „Eigene Regeln" does not fold it for the next.
function memoryStorage(): Storage {
    const m = new Map<string, string>();
    return {
        get length() { return m.size; },
        clear: () => m.clear(),
        getItem: (k) => m.get(k) ?? null,
        key: (i) => [...m.keys()][i] ?? null,
        removeItem: (k) => { m.delete(k); },
        setItem: (k, v) => { m.set(k, String(v)); },
    };
}

let list: RoleTemplate[];

beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal('localStorage', memoryStorage());
    list = [
        role({ id: 'research', isDefault: true, name: { de: 'Forschungsassistent', en: 'Research assistant' }, usedBy: 3 }),
        role({ id: 'tutor', name: { de: 'Tutor', en: '' }, usedBy: 1 }),
        role({ id: 't-1', name: { de: 'Neu', en: '' } }),
    ];
    mockedAxios.get.mockImplementation(async (url: string) => ({
        data: url.includes('role-templates') ? list
            : url.includes('kb-behavior/catalog') ? catalog
                : url.includes('rag-system-prompt') ? { prompt: 'Use the search.' } : [],
    }));
    mockedAxios.put.mockImplementation(async () => ({ data: list }));
});

function renderTab() {
    const footer = document.createElement('div');
    document.body.appendChild(footer);
    render(<AdminTemplatesTab footerSlot={footer} />);
    return footer;
}

// Oracle: developer ruling 28.10.2026 — the default roles are defined in the
// admin console („Vorlagen"), with their cover colours; a role topics use can
// only be disabled, not deleted.
describe('AdminTemplatesTab', () => {
    it('lists the roles in the session language, the default and the use count', async () => {
        renderTab();
        expect(await screen.findByText('Research assistant')).toBeInTheDocument();
        // No English name: the German one.
        expect(screen.getByText('Tutor')).toBeInTheDocument();
        expect(screen.getByText('Default role')).toBeInTheDocument();
        expect(screen.getByText('Used in 3 topics')).toBeInTheDocument();
    });

    it('cannot delete a role topics use, but can delete an unused one', async () => {
        renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        expect(await screen.findByRole('menuitem', { name: /Delete \(in use\)/ })).toHaveAttribute('data-disabled');
        await userEvent.keyboard('{Escape}');
        mockedAxios.delete.mockResolvedValue({ data: list.slice(0, 2) });
        await userEvent.click(screen.getByRole('button', { name: 'Actions for Neu' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^delete$/i }));
        await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringContaining('/api/admin/role-templates/t-1')));
    });

    // Oracle: developer rulings 30./31.10.2026 — one colour per role, no icon
    // choice; the admin writes in their own language and the server
    // translates the other one after the save (no language switch here).
    it('saves an edited role in the admin language, with one colour', async () => {
        const footer = renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        expect(screen.queryByRole('radiogroup', { name: 'Icon' })).toBeNull();
        expect(screen.queryByRole('button', { name: 'German' })).toBeNull();
        // No English name yet: the German one to start from.
        const nameField = await screen.findByRole('textbox', { name: 'Name' });
        expect(nameField).toHaveValue('Tutor');
        await userEvent.type(nameField, ' new');
        await userEvent.clear(screen.getByLabelText('Colour'));
        await userEvent.type(screen.getByLabelText('Colour'), '#ABCDEF');
        const save = Array.from(footer.querySelectorAll('button')).find(b => b.textContent?.includes('Save'));
        await userEvent.click(save!);
        await waitFor(() => expect(mockedAxios.put).toHaveBeenCalled());
        expect(mockedAxios.post).not.toHaveBeenCalled();
        const [url, body] = mockedAxios.put.mock.calls[0] as [string, RoleTemplate];
        expect(url).toContain('/api/admin/role-templates/tutor');
        expect(body).toMatchObject({
            lang: 'en', name: { de: 'Tutor', en: 'Tutor new' }, prompt: { de: 'P', en: 'P' },
            cover: { from: '#ABCDEF', to: '#ABCDEF' }, icon: 'sparkles', start: null,
            // Untouched rules stay unset: the role keeps the catalog's defaults.
            rules: null,
        });
        expect(body).not.toHaveProperty('usedBy');
    });

    // Oracle: developer ruling 31.10.2026 — a template sets how its chat starts
    // (input field, with suggestions, an instruction, a file upload), never the
    // role selection.
    it('sets how a chat in the role starts', async () => {
        const footer = renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        await userEvent.click(await screen.findByRole('button', { name: 'Instruction' }));
        expect(screen.queryByRole('button', { name: /role selection/i })).toBeNull();
        const save = () => Array.from(footer.querySelectorAll('button')).find(b => b.textContent?.includes('Save'))!;
        // An instruction needs its text.
        expect(save()).toBeDisabled();
        await userEvent.type(screen.getByRole('textbox', { name: 'Instruction Tutor' }), 'Summarise the script');
        await userEvent.click(save());
        await waitFor(() => expect(mockedAxios.put).toHaveBeenCalled());
        expect((mockedAxios.put.mock.calls[0][1] as RoleTemplate).start).toMatchObject({
            kind: 'task', send: true, text: { de: '', en: 'Summarise the script' },
        });
    });

    // Oracle: Atlas#341 — a template's editor is the topic's role editor, with
    // the rules section: the catalog rules switch, own rules are written in the
    // admin's language (the server translates them), and what is set is saved.
    it('edits the rules of a role, as a topic edits its own role', async () => {
        const footer = renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        // The catalog's defaults while the template has none of its own.
        const plain = await screen.findByRole('switch', { name: 'Use plain language.' });
        expect(screen.getByRole('switch', { name: 'Answer briefly.' })).toBeChecked();
        expect(plain).not.toBeChecked();
        await userEvent.click(plain);
        await userEvent.click(screen.getByRole('button', { name: /own rules/i }));
        await userEvent.click(screen.getByRole('button', { name: /add rule/i }));
        await userEvent.type(screen.getByRole('textbox', { name: 'New rule' }), 'Name deadlines in bold.{Enter}');
        expect(screen.getByRole('switch', { name: 'Name deadlines in bold.' })).toBeChecked();
        const save = Array.from(footer.querySelectorAll('button')).find(b => b.textContent?.includes('Save'));
        await userEvent.click(save!);
        await waitFor(() => expect(mockedAxios.put).toHaveBeenCalled());
        const body = mockedAxios.put.mock.calls[0][1] as RoleTemplate;
        expect(body.rules?.rules).toEqual({ short: true, plain: true });
        expect(body.rules?.customRules).toEqual([
            expect.objectContaining({ on: true, text: { de: '', en: 'Name deadlines in bold.' } }),
        ]);
    });

    // Oracle: Atlas#341 — the rules a template already has are what the editor shows.
    it('shows the rules a role has', async () => {
        list[1] = role({
            id: 'tutor', name: { de: 'Tutor', en: '' },
            rules: { rules: { short: false }, customRules: [{ id: 'r-1', text: { de: 'Nur Deutsch.', en: 'German only.' }, on: true }] },
        });
        renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        expect(await screen.findByRole('switch', { name: 'Answer briefly.' })).not.toBeChecked();
        await userEvent.click(screen.getByRole('button', { name: /own rules/i }));
        expect(await screen.findByRole('switch', { name: 'German only.' })).toBeChecked();
    });

    // Oracle: Atlas#341 — the AI help of the role editor runs for templates
    // too, on the admin's route (no topic).
    it('revises the prompt with the AI help, without a topic', async () => {
        mockedAxios.post.mockResolvedValue({ data: { prompt: 'Revised.' } });
        renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        await userEvent.type(await screen.findByRole('textbox', { name: /revise/i }), 'Shorter{Enter}');
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringContaining('/api/admin/role-templates/role-writer/revise'),
            { prompt: 'P', instruction: 'Shorter', language: 'en' },
        ));
        expect(await screen.findByDisplayValue('Revised.')).toBeInTheDocument();
    });

    // Oracle: review of Atlas#341 — an AI answer lands on the editor as it is
    // then: a rule switched while it ran stays switched.
    it('keeps a rule switched while the AI help runs', async () => {
        let answer: (v: { data: { prompt: string } }) => void = () => undefined;
        mockedAxios.post.mockImplementation(() => new Promise(r => { answer = r; }));
        const footer = renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        await userEvent.type(await screen.findByRole('textbox', { name: /revise/i }), 'Shorter{Enter}');
        await userEvent.click(screen.getByRole('switch', { name: 'Use plain language.' }));
        answer({ data: { prompt: 'Revised.' } });
        expect(await screen.findByDisplayValue('Revised.')).toBeInTheDocument();
        expect(screen.getByRole('switch', { name: 'Use plain language.' })).toBeChecked();
        const save = Array.from(footer.querySelectorAll('button')).find(b => b.textContent?.includes('Save'));
        await userEvent.click(save!);
        await waitFor(() => expect(mockedAxios.put).toHaveBeenCalled());
        const body = mockedAxios.put.mock.calls[0][1] as RoleTemplate;
        expect(body.prompt.en).toBe('Revised.');
        expect(body.rules?.rules.plain).toBe(true);
    });

    // Oracle: review of Atlas#341 — two AI answers landing together (prompt
    // revision and description) both apply; neither undoes the other.
    it('applies a revision and a description that land together', async () => {
        const pending: Record<string, (v: unknown) => void> = {};
        mockedAxios.post.mockImplementation((url: string) => new Promise((r) => { pending[url.split('/').pop()!] = r; }));
        renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        await userEvent.type(await screen.findByRole('textbox', { name: /revise/i }), 'Shorter{Enter}');
        await userEvent.click(screen.getByRole('button', { name: /from the prompt|describe/i }));
        await waitFor(() => expect(Object.keys(pending)).toEqual(expect.arrayContaining(['revise', 'describe'])));
        await act(async () => {
            pending.revise({ data: { prompt: 'Revised.' } });
            pending.describe({ data: { description: 'Helps briefly.' } });
        });
        expect(await screen.findByDisplayValue('Revised.')).toBeInTheDocument();
        expect(screen.getByDisplayValue('Helps briefly.')).toBeInTheDocument();
        expect(screen.getByRole('textbox', { name: /revise/i })).not.toBeDisabled();
    });
    // Oracle: review of Atlas#341 — the save waits for the AI's description:
    // saved before it lands, the answer would be dropped with the editor.
    it('holds the save while the AI writes the description', async () => {
        let answer: (v: { data: { description: string } }) => void = () => undefined;
        mockedAxios.post.mockImplementation(() => new Promise(r => { answer = r; }));
        const footer = renderTab();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tutor' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^edit$/i }));
        const save = () => Array.from(footer.querySelectorAll('button')).find(b => b.textContent?.includes('Save'))!;
        await waitFor(() => expect(save()).not.toBeDisabled());
        await userEvent.click(screen.getByRole('button', { name: /from the prompt|describe/i }));
        await waitFor(() => expect(save()).toBeDisabled());
        await act(async () => { answer({ data: { description: 'Helps briefly.' } }); });
        expect(await screen.findByDisplayValue('Helps briefly.')).toBeInTheDocument();
        expect(save()).not.toBeDisabled();
    });
});
