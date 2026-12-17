import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, it, expect, vi } from 'vitest';
import { KbSettingsDialog } from './KbSettingsDialog';
import { SOURCE_FLAG_DEFAULTS } from '../../utils/kbRoleRights';
import type { KnowledgeBase } from '../../types';
import axios from 'axios';
import { createPortal } from 'react-dom';

const showConfirm = vi.fn<(message: string, title?: string) => Promise<boolean>>();
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k, language: 'de' }) }));
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm }) }));
vi.mock('axios', () => ({ default: { get: vi.fn(() => Promise.resolve({ data: { prompt: '' } })), put: vi.fn() } }));
// Startseite + Verhalten load their own settings; they have their own suite
// (kbSettings/assistant/AssistantSettings.test.tsx). Here a clean, loaded state.
vi.mock('../kbSettings/assistant/api', async (importOriginal) => {
    const actual = await importOriginal<typeof import('../kbSettings/assistant/api')>();
    const behavior = { version: 1, activeRoleId: 'research', customRoles: [], roleRules: {} };
    const startPage = {
        version: 1, roleEntries: [], roleEntriesOn: true, questionsOn: true, questionMode: 'dynamic', dynamicCount: 4,
        fixedQuestions: [], startMode: 'input', uploadLabel: '',
    };
    return {
        ...actual,
        fetchBehavior: vi.fn(async () => ({ behavior, customized: true, language: 'de' })),
        fetchStartPage: vi.fn(async () => ({ startPage, configured: false })),
        fetchCategoryCatalog: vi.fn(async () => []),
        fetchKbCategory: vi.fn(async () => null),
        fetchBehaviorCatalog: vi.fn(async () => ({
            language: 'de', roles: [{ id: 'research', name: 'Forschung', description: '', prompt: 'P', icon: 'graduation-cap', isDefault: true }],
            ruleGroups: [], rulesHeading: 'Regeln:',
            limits: { promptMax: 8000, roleNameMax: 80, ruleMax: 300, customRolesMax: 20, customRulesMax: 20 },
        })),
        fetchStarterQuestions: vi.fn(async () => []),
        resetBehavior: vi.fn(async () => ({ behavior, customized: false, language: 'de' })),
    };
});
// The members panel has its own suite (kbSettings/KbMembersPanel.test.tsx); here only where it shows.
vi.mock('../kbSettings/KbMembersPanel', () => ({
    KbMembersPanel: ({ kb, roleDrafts, onRoleDraftChange, revision, view, onViewChange, footerSlot, onMemberCount }: {
        kb: { id: string }; roleDrafts: Record<string, string>; onMemberCount?: (n: number) => void;
        onRoleDraftChange: (userId: string, role: string | null) => void; revision: number;
        view: string; onViewChange: (view: 'members' | 'add') => void; footerSlot?: HTMLElement | null;
    }) => (
        <div>
            <p>members-panel {kb.id} {view}</p>
            <p>drafts {JSON.stringify(roleDrafts)} revision {revision}</p>
            {/* eslint-disable design-system/no-raw-ui-elements -- test stub of the panel, not UI */}
            <button type="button" onClick={() => onRoleDraftChange('u3', 'edit')}>draft-role</button>
            <button type="button" onClick={() => onRoleDraftChange('u3', 'admin')}>draft-admin</button>
            <button type="button" onClick={() => onViewChange('add')}>open-add</button>
            <button type="button" onClick={() => onMemberCount?.(2)}>member-added</button>
            {view === 'add' && footerSlot && createPortal(
                <button type="button" onClick={() => onViewChange('members')}>add-view-action</button>, footerSlot)}
            {/* eslint-enable design-system/no-raw-ui-elements */}
        </div>
    ),
}));

beforeEach(() => { showConfirm.mockReset(); vi.mocked(axios.put).mockReset(); });

const renderDialog = ({
    dirty = false,
    onSave = vi.fn(() => Promise.resolve(true)),
    onClose = vi.fn(),
} = {}) => {
    const props = {
        onSave, onClose, onUpdateKb: vi.fn(() => Promise.resolve(true)),
        kb: { id: 'kb-1', name: 'KB', description: null, myRole: 'owner' } as KnowledgeBase,
        flags: { ...SOURCE_FLAG_DEFAULTS }, onFlagsChange: vi.fn(), dirty,
    };
    const view = render(<KbSettingsDialog {...props} />);
    return { ...view, props, onSave, onClose };
};

// Oracle: Sten's mockup of 2026-10-16 — "Keine Änderungen" on the left while
// nothing changed, Speichern disabled until something did; Löschen only on
// the Verhalten section.
describe('KbSettingsDialog footer', () => {
    it('says nothing changed and keeps Speichern disabled while clean', () => {
        renderDialog();
        expect(screen.getByText('kbSettingsNoChanges')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: /save/ })).toBeDisabled();
    });

    it('enables Speichern once something changed and says so', () => {
        renderDialog({ dirty: true });
        expect(screen.queryByText('kbSettingsNoChanges')).toBeNull();
        expect(screen.getByText('asstUnsaved')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: /save/ })).toBeEnabled();
    });

    it('offers Löschen on Verhalten only', async () => {
        renderDialog();
        // It opens on Startseite: no Löschen there.
        expect(screen.queryByRole('button', { name: /delete/ })).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabBehavior' }));
        expect(await screen.findByRole('button', { name: /delete/ })).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabRoles' }));
        expect(screen.queryByRole('button', { name: /delete/ })).toBeNull();
    });
});

// Oracle: KI-904 acceptance — Speichern keeps the dialog open on the same section
// with a visible saved state; a failed save keeps it open with the error.
describe('KbSettingsDialog saving', () => {
    it('stays open on the same section and says Gespeichert after a save', async () => {
        const { props, rerender, onSave, onClose } = renderDialog({ dirty: true });
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabRoles' }));
        await userEvent.click(screen.getByRole('button', { name: /save/ }));
        // The parent's drafts reset to the stored values once the save landed.
        rerender(<KbSettingsDialog {...props} dirty={false} />);
        expect(onSave).toHaveBeenCalledTimes(1);
        expect(onClose).not.toHaveBeenCalled();
        expect(screen.getByRole('dialog', { name: 'kbSettingsTitle' })).toBeInTheDocument();
        expect(screen.getByRole('heading', { level: 2, name: 'kbSettingsTabRoles' })).toBeInTheDocument();
        expect(screen.getByText('kbSettingsSaved')).toBeInTheDocument();
    });

    it('keeps the dialog open and shows the error when the save fails', async () => {
        const { onClose } = renderDialog({ dirty: true, onSave: vi.fn(() => Promise.resolve(false)) });
        await userEvent.click(screen.getByRole('button', { name: /save/ }));
        expect(await screen.findByRole('alert')).toHaveTextContent('settingsUpdateError');
        expect(onClose).not.toHaveBeenCalled();
        expect(screen.getByRole('button', { name: /save/ })).toBeEnabled();
    });
});

// Oracle: KI-904 acceptance — closing with unsaved changes asks for
// confirmation; without changes it closes directly.
describe('KbSettingsDialog closing', () => {
    it('closes without asking when nothing changed', async () => {
        const { onClose } = renderDialog();
        await userEvent.click(screen.getByRole('button', { name: 'cancel' }));
        expect(showConfirm).not.toHaveBeenCalled();
        expect(onClose).toHaveBeenCalledTimes(1);
    });

    it('asks before discarding changes and stays open when the user declines', async () => {
        showConfirm.mockResolvedValue(false);
        const { onClose } = renderDialog({ dirty: true });
        await userEvent.keyboard('{Escape}');
        expect(showConfirm).toHaveBeenCalledWith('kbSettingsDiscardMessage', 'kbSettingsDiscardTitle', {
            tone: 'destructive', confirmLabel: 'kbSettingsDiscardConfirm',
        });
        expect(onClose).not.toHaveBeenCalled();
    });

    it('discards and closes when the user confirms', async () => {
        showConfirm.mockResolvedValue(true);
        const { onClose } = renderDialog({ dirty: true });
        await userEvent.click(screen.getByRole('button', { name: 'close' }));
        expect(showConfirm).toHaveBeenCalledTimes(1);
        expect(onClose).toHaveBeenCalledTimes(1);
    });
});

// Oracle: developer ruling 2026-11-04 — the RAG configuration is never part
// of the topic's settings; it is „RAG-Settings" on the topic card.
describe('KbSettingsDialog RAG configuration', () => {
    it('shows no entry under Verhalten', async () => {
        renderDialog();
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabBehavior' }));
        await screen.findByRole('button', { name: /delete/ });
        expect(screen.queryByRole('button', { name: /kbAdvancedSettings/ })).toBeNull();
    });
});

// Oracle: the developer's ask of 2026-10-20 — the topic settings are searchable
// like the user settings.
describe('KbSettingsDialog search', () => {
    it('finds Berechtigungen by one of its rights', async () => {
        renderDialog();
        await userEvent.type(screen.getByRole('searchbox', { name: 'settingsSearch' }), 'kbSettingsKeywordsRoles');
        // The open section (Startseite) drops out once its rows have had their moment to match (DS 0.71).
        expect(await screen.findByRole('heading', { level: 2, name: 'kbSettingsTabRoles' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'kbSettingsTabBehavior' })).toBeNull();
    });
});

// Oracle: the developer's ask of 2026-10-20 — the members dialog's settings
// move into this window as a "Mitglieder" section.
describe('KbSettingsDialog members', () => {
    it('opens straight on Mitglieder when asked to („Teilen" on a card)', async () => {
        render(
            <KbSettingsDialog
                kb={{ id: 'kb-1', name: 'KB', description: null, myRole: 'owner' } as KnowledgeBase} initialSection="members"
                onSave={vi.fn(() => Promise.resolve(true))} onUpdateKb={vi.fn(() => Promise.resolve(true))}
                onClose={vi.fn()} flags={{ ...SOURCE_FLAG_DEFAULTS }} onFlagsChange={vi.fn()} dirty={false}
            />,
        );
        expect(screen.getByRole('heading', { level: 2, name: 'members' })).toBeInTheDocument();
        expect(await screen.findByText('members-panel kb-1 members')).toBeInTheDocument();
    });

    it('shows the members panel for this KB in the Mitglieder section', async () => {
        renderDialog();
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        expect(screen.getByRole('heading', { level: 2, name: 'members' })).toBeInTheDocument();
        expect(await screen.findByText('members-panel kb-1 members')).toBeInTheDocument();
    });

    it('goes to Mitglieder from the assign button in Berechtigungen', async () => {
        renderDialog();
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabRoles' }));
        await userEvent.click(screen.getAllByRole('button', { name: 'rrAssignPeople' })[0]);
        expect(screen.getByRole('heading', { level: 2, name: 'members' })).toBeInTheDocument();
    });
});

// Oracle: the developer's report of 2026-10-20 — changing a member's role must
// enable Speichern like any other edit, and Speichern applies it.
describe('KbSettingsDialog member roles', () => {
    const draftRole = async () => {
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        await userEvent.click(await screen.findByRole('button', { name: 'draft-role' }));
    };

    it('enables Speichern for a role draft and PUTs it on save', async () => {
        vi.mocked(axios.put).mockResolvedValue({ status: 204 });
        const { onSave } = renderDialog();
        await draftRole();
        expect(screen.getByRole('button', { name: /save/ })).toBeEnabled();
        await userEvent.click(screen.getByRole('button', { name: /save/ }));
        expect(axios.put).toHaveBeenCalledWith(expect.stringContaining('/api/kb/kb-1/members/u3'), { role: 'edit' });
        // Nothing else was dirty, so the KB itself was not patched.
        expect(onSave).not.toHaveBeenCalled();
        expect(await screen.findByText('kbSettingsSaved')).toBeInTheDocument();
        expect(screen.getByText('drafts {} revision 1')).toBeInTheDocument();
    });

    it('keeps a draft whose save failed and reports the error', async () => {
        vi.mocked(axios.put).mockRejectedValue(new Error('boom'));
        renderDialog();
        await draftRole();
        await userEvent.click(screen.getByRole('button', { name: /save/ }));
        expect(await screen.findByRole('alert')).toHaveTextContent('settingsUpdateError');
        expect(screen.getByText('drafts {"u3":"edit"} revision 1')).toBeInTheDocument();
    });

    it('keeps a role changed while the save was in flight', async () => {
        let finish: (v: unknown) => void = () => {};
        vi.mocked(axios.put).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
        renderDialog();
        await draftRole();
        await userEvent.click(screen.getByRole('button', { name: /save/ }));
        // A second change to the same member while the PUT for 'edit' is pending.
        await userEvent.click(screen.getByRole('button', { name: 'draft-admin' }));
        await act(async () => { finish({ status: 204 }); });
        expect(await screen.findByText('drafts {"u3":"admin"} revision 1')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: /save/ })).toBeEnabled();
    });

    it('asks before discarding a role draft', async () => {
        showConfirm.mockResolvedValue(false);
        const { onClose } = renderDialog();
        await draftRole();
        await userEvent.click(screen.getByRole('button', { name: 'cancel' }));
        expect(showConfirm).toHaveBeenCalledTimes(1);
        expect(onClose).not.toHaveBeenCalled();
    });
});

// Oracle: the developer's report of 2026-10-20 — one row of actions per
// screen: while „Mitglieder hinzufügen" is open its actions own the footer.
describe('KbSettingsDialog adding members', () => {
    it('hands the footer to the add view and takes it back afterwards', async () => {
        renderDialog({ dirty: true });
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        await userEvent.click(await screen.findByRole('button', { name: 'open-add' }));
        expect(await screen.findByRole('button', { name: 'add-view-action' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: /save/ })).toBeNull();
        expect(screen.queryByRole('button', { name: 'cancel' })).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'add-view-action' }));
        expect(screen.getByRole('button', { name: /save/ })).toBeEnabled();
    });

    it('returns to the member list when another section is chosen', async () => {
        renderDialog();
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        await userEvent.click(await screen.findByRole('button', { name: 'open-add' }));
        await userEvent.click(screen.getByRole('button', { name: 'kbSettingsTabRoles' }));
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        expect(await screen.findByText('members-panel kb-1 members')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: /save/ })).toBeInTheDocument();
    });
});

// Oracle: feedback only comes from members who do not manage the topic, so a
// private topic only its owner belongs to has no Feedback section (Sten, 2026-12-10).
describe('KbSettingsDialog feedback section', () => {
    const dialog = (kb: Partial<KnowledgeBase>, initialSection?: 'feedback') => render(
        <KbSettingsDialog
            kb={{ id: 'kb-1', name: 'KB', description: null, myRole: 'owner', ...kb } as KnowledgeBase} initialSection={initialSection}
            onSave={vi.fn(() => Promise.resolve(true))} onUpdateKb={vi.fn(() => Promise.resolve(true))}
            onClose={vi.fn()} flags={{ ...SOURCE_FLAG_DEFAULTS }} onFlagsChange={vi.fn()} dirty={false}
        />,
    );

    it('hides Feedback on a private topic only its owner belongs to, also when asked for it', () => {
        dialog({ visibility: 'private', memberCount: 1 }, 'feedback');
        expect(screen.queryByRole('button', { name: 'fbTitle' })).not.toBeInTheDocument();
        expect(screen.queryByRole('heading', { level: 2, name: 'fbTitle' })).not.toBeInTheDocument();
    });

    it('shows Feedback on a shared or public topic', () => {
        const { unmount } = dialog({ visibility: 'private', memberCount: 3 });
        expect(screen.getByRole('button', { name: 'fbTitle' })).toBeInTheDocument();
        unmount();
        dialog({ visibility: 'public', memberCount: 0 });
        expect(screen.getByRole('button', { name: 'fbTitle' })).toBeInTheDocument();
    });

    it('shows Feedback as soon as the first colleague is added', async () => {
        dialog({ visibility: 'private', memberCount: 1 });
        expect(screen.queryByRole('button', { name: 'fbTitle' })).not.toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: 'members' }));
        await userEvent.click(await screen.findByRole('button', { name: 'member-added' }));
        expect(screen.getByRole('button', { name: 'fbTitle' })).toBeInTheDocument();
    });
});

