import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { LeaveGuard } from '../ui/LeaveGuard';
import { Check, Globe, History, House, Info, Loader2, MessageSquare, Shield, SlidersHorizontal, Trash2, Users } from 'lucide-react';
import { Button, SettingsDialog, Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useModalContext } from '../../contexts/ModalContext';
import { setKbPreview } from '../../preview/kbPreview';
import { kbHeldRole, kbSuperadminElevated } from '../../utils/kbAccess';
import type { KbAssignableRole, KbSettingsSection, KbSourceFlags, KnowledgeBase } from '../../types';
import { KbRolesRightsTab } from '../kbSettings/KbRolesRightsTab';
import { kbSettingsKeywords } from '../kbSettings/kbSettingsSearchKeywords';
import { BehaviorSection } from '../kbSettings/assistant/BehaviorSection';
import { StartPageSection } from '../kbSettings/assistant/StartPageSection';
import { chatStartIncomplete } from '../kbSettings/assistant/startPageModel';
import { allRoles } from '../kbSettings/assistant/roleModel';
import { VersionHistorySection } from '../kbSettings/assistant/VersionHistorySection';
import { AssistantSettingsContext, useAssistantSettingsStore, type AssistantSettings } from '../kbSettings/assistant/useAssistantSettings';

// Only loaded when their section is opened.
const FeedbackSection = lazy(() => import('../kbSettings/feedback/FeedbackSection').then(m => ({ default: m.FeedbackSection })));
const PublicationSection = lazy(() => import('../kbSettings/publication/PublicationSection').then(m => ({ default: m.PublicationSection })));
const KbMembersPanel = lazy(() => import('../kbSettings/KbMembersPanel').then(m => ({ default: m.KbMembersPanel })));

interface KbSettingsDialogProps {
    /** Saves the drafted source flags (Berechtigungen); resolves false when the save failed. */
    onSave: () => Promise<boolean>;
    /** PATCH /api/kb/{id} through the app's KB store: brings the KB lists in step after a save. */
    onUpdateKb: (update: Record<string, unknown>) => Promise<boolean>;
    /** Drops the drafts and closes. Called only once a dirty close was confirmed. */
    onClose: () => void;
    /** Drafted per-KB source flags for the "Berechtigungen" tab. */
    flags: KbSourceFlags;
    onFlagsChange: (next: KbSourceFlags) => void;
    /** The KB being edited, for the Mitglieder section. */
    kb: KnowledgeBase;
    /** The section it opens on: the gear opens Startseite, „Teilen" Mitglieder. */
    initialSection?: KbSettingsSection;
    /** The open section, when the caller owns it (the app: `?topic=<section>`). Without it the dialog keeps its own. */
    section?: KbSettingsSection;
    onSectionChange?: (section: KbSettingsSection) => void;
    /** The flags changed: enables Speichern (so do the drafts held here). */
    dirty: boolean;
    /** Offer „Vorschau als …" on Berechtigungen. Off where the topic is not open behind the dialog (admin console). */
    previewable?: boolean;
}

/** The section body while the assistant settings load or failed to. */
function AssistantGate({ store, children }: { store: AssistantSettings; children: React.ReactNode }) {
    const { t } = useTheme();
    if (store.status === 'loading') return <Loader2 className="mt-6 size-5 animate-spin text-on-surface-variant" aria-label={t('loading')} />;
    if (store.status === 'error') {
        return (
            <div className="pt-6">
                <Alert tone="warning" icon={<Info />}><AlertDescription>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('asstLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={store.retry}>{t('asstRetry')}</Button>
                    </span>
                </AlertDescription></Alert>
            </div>
        );
    }
    return <>{children}</>;
}

type SaveStatus = 'idle' | 'saving' | 'saved' | 'error' | 'invalid';

/**
 * „Thema-Einstellungen" (gear in the topic header): the DS settings window,
 * the same one as the user settings, with five searchable sections:
 *   - Startseite: the start page as members see it, each block edited in
 *     place — the title card (title, category, description, gradient) and
 *     how a chat starts (input field with suggestions, file upload, or role
 *     cards) (StartPageSection).
 *   - Verhalten: the role the assistant answers in, its rules and a preview
 *     of the compiled prompt (BehaviorSection). Startseite and Verhalten edit
 *     ONE draft (useAssistantSettingsStore), so the cross-links between them
 *     — a role offered as a starter, a role deleted with its cards — hold
 *     before anything is saved, and they are saved as one version.
 *   - Berechtigungen: the KB's role × right matrix (KbRolesRightsTab).
 *   - Mitglieder: members, invites and invite links (KbMembersPanel). Role
 *     changes are drafts saved with the rest; adding and removing members,
 *     ownership and invite links apply at once (each has its own confirm or
 *     submit).
 *   - Versionsverlauf: the versions of Startseite + Verhalten, with restore
 *     (VersionHistorySection). It has no footer: nothing there is a draft.
 *
 * Modal on purpose: the rest of the app is inert while it is open, so the
 * sidebars cannot switch the chat or open a source behind the settings.
 * Full screen on phones; from `sm` the DS `size="xl"` window (1120×860, capped
 * by the viewport), so switching sections does not resize it.
 *
 * Unlike the user settings these are saved explicitly, so it carries a
 * footer for every section: Speichern saves what changed and keeps the dialog
 * open on the same section, with the outcome in the status on the left
 * ("Keine Änderungen", "Ungespeicherte Änderungen", "Speichern…",
 * "Gespeichert", or the error). Löschen (the behavior: no role, no rule) only
 * shows on Verhalten. Only X, Escape, a click on the
 * overlay and Abbrechen close it, and with unsaved changes they ask first.
 */
export function KbSettingsDialog({
    kb, initialSection = 'start', section: ownedSection, onSectionChange, onSave, onUpdateKb, onClose, flags, onFlagsChange, dirty, previewable = true,
}: KbSettingsDialogProps) {
    const { t } = useTheme();
    const { showConfirm } = useModalContext();
    const [localSection, setLocalSection] = useState<KbSettingsSection>(initialSection);
    // Feedback only arrives from members who do not manage the topic, so a
    // private topic nobody else belongs to has none: no Feedback section.
    // The members panel reports its count, so adding the first colleague shows Feedback at once.
    const [memberCount, setMemberCount] = useState(kb.memberCount);
    const hasFeedback = kb.visibility === 'public' || memberCount === undefined || memberCount > 1;
    const requested = ownedSection ?? localSection;
    const section = requested === 'feedback' && !hasFeedback ? 'start' : requested;
    const setSection = onSectionChange ?? setLocalSection;
    const [status, setStatus] = useState<SaveStatus>('idle');
    const saving = status === 'saving';

    // Startseite + Verhalten: one draft, loaded when the dialog opens.
    const openSection = useCallback((s: KbSettingsSection) => setSection(s), [setSection]);
    const assistant = useAssistantSettingsStore({ kb, onUpdateKb, onOpenSection: openSection });
    // The topic's roles are data, not labels: their names find Verhalten (and Startseite while its
    // chat start offers role cards) in the settings search.
    const roleNames = allRoles(assistant.catalog, assistant.draft?.behavior).map(r => r.name).filter(Boolean);
    const startShowsRoles = assistant.draft?.startPage.startMode === 'roles';
    // While a role is created or edited, Verhalten owns the footer (through the slot).
    const [roleEditorOpen, setRoleEditorOpen] = useState(false);
    // …and whether it holds changes not yet applied to the draft.
    const [roleEditorDirty, setRoleEditorDirty] = useState(false);

    // Member role changes (Mitglieder) are drafts too, held here because the
    // panel lives only while its section is shown. Adding and removing members
    // stay immediate — each has its own confirm or submit.
    const [roleDrafts, setRoleDrafts] = useState<Record<string, KbAssignableRole>>({});
    // Mitglieder's list ↔ „Mitglieder hinzufügen". While adding, that view owns
    // the footer (its own Abbrechen/Hinzufügen or Fertig, through the slot) and
    // the window's Abbrechen/Speichern step aside: one row of actions per
    // screen. Leaving the section returns to the list.
    const [membersView, setMembersView] = useState<'members' | 'add'>('members');
    const [footerSlot, setFooterSlot] = useState<HTMLDivElement | null>(null);
    const addingMembers = section === 'members' && membersView === 'add';
    const editingRole = section === 'behavior' && roleEditorOpen;
    // Feedback and Veröffentlichung hold no drafts: their own actions take the footer.
    const ownFooter = section === 'feedback' || section === 'publication';
    const [membersRevision, setMembersRevision] = useState(0);
    const setRoleDraft = (userId: string, role: KbAssignableRole | null) => setRoleDrafts(prev => {
        const next = { ...prev };
        if (role) next[userId] = role; else delete next[userId];
        return next;
    });
    const anyDirty = dirty || assistant.dirty || roleEditorDirty || Object.keys(roleDrafts).length > 0;
    // A title is required, and the chat start must be fully set up.
    // Speichern stays enabled: a click on an incomplete state shows what is missing instead of saving.
    const invalid = !!assistant.draft && (!assistant.draft.title.trim() || chatStartIncomplete(assistant.draft.startPage, assistant.draft.behavior.activeRoleId, assistant.catalog?.roles));
    const trySave = () => {
        if (invalid) {
            assistant.revealErrors();
            setSection('start');
            setStatus('invalid');
            return;
        }
        void run(save);
    };

    // One PUT per changed member. A failed one keeps its draft, so the select
    // still shows it and Speichern can retry; the list is read again either way.
    // Only the drafts that were saved — and still hold the value that was
    // saved — are dropped: a role changed while the requests were in flight
    // stays a draft instead of being overwritten by the earlier snapshot.
    const saveRoleDrafts = async () => {
        const entries = Object.entries(roleDrafts);
        if (entries.length === 0) return true;
        const results = await Promise.allSettled(entries.map(([userId, role]) =>
            axios.put(`${API_BASE_URL}/api/kb/${kb.id}/members/${userId}`, { role })));
        setRoleDrafts(prev => {
            const next = { ...prev };
            entries.forEach(([userId, role], i) => {
                if (results[i].status === 'fulfilled' && next[userId] === role) delete next[userId];
            });
            return next;
        });
        setMembersRevision(r => r + 1);
        return results.every(r => r.status === 'fulfilled');
    };

    const run = async (action: () => Promise<boolean>) => {
        setStatus('saving');
        setStatus(await action() ? 'saved' : 'error');
    };
    const save = async () => {
        const kbSaved = dirty ? await onSave() : true;
        const assistantSaved = assistant.dirty ? await assistant.save() : true;
        const rolesSaved = await saveRoleDrafts();
        return kbSaved && assistantSaved && rolesSaved;
    };

    const confirmDiscard = () => showConfirm(t('kbSettingsDiscardMessage'), t('kbSettingsDiscardTitle'), {
        tone: 'destructive', confirmLabel: t('kbSettingsDiscardConfirm'),
    });
    // Set once a close is confirmed, so the navigation that close makes (the
    // dialog lives in `?topic=`) is not asked about a second time.
    const leaving = useRef(false);
    // New unsaved changes after a confirmed close that did not unmount the
    // dialog re-arm the guard.
    useEffect(() => { if (anyDirty) leaving.current = false; }, [anyDirty]);
    const requestClose = async (): Promise<boolean> => {
        if (saving) return false;
        if (anyDirty && !await confirmDiscard()) return false;
        leaving.current = true;
        onClose();
        return true;
    };

    // "Gespeichert" holds only until the next edit; an error stays until the
    // next attempt, so it is still readable after the user starts fixing it.
    let statusText: string | null = null;
    if (status === 'saving') statusText = t('saving');
    else if (status === 'error') statusText = assistant.saveError === 'conflict' ? t('asstConflict') : t('settingsUpdateError');
    else if (status === 'invalid') statusText = t('asstSaveIncomplete');
    else if (!anyDirty) statusText = status === 'saved' ? t('kbSettingsSaved') : t('kbSettingsNoChanges');

    const failed = status === 'error' || status === 'invalid';
    const unsaved = anyDirty && status !== 'saving' && !failed;

    return (
        <AssistantSettingsContext.Provider value={assistant}>
            <LeaveGuard when={anyDirty} allow={leaving} confirm={confirmDiscard} />
            <SettingsDialog
                open
                onOpenChange={(open) => { if (!open) void requestClose(); }}
                value={section}
                onValueChange={(v) => {
                    setSection(v as KbSettingsSection);
                    if (v !== 'members') setMembersView('members');
                }}
                size="xl"
                title={t('kbSettingsTitle')}
                closeLabel={t('close')}
                maximizable
                maximizeLabel={t('dialogMaximize')}
                restoreLabel={t('dialogRestore')}
                searchPlaceholder={t('settingsSearch')}
                emptyLabel={t('settingsNoMatch')}
                sections={[
                    {
                        value: 'start',
                        label: t('asstStartPage'),
                        icon: <House aria-hidden="true" />,
                        keywords: [...kbSettingsKeywords('start', t), ...(startShowsRoles ? roleNames : [])],
                        content: <AssistantGate store={assistant}><StartPageSection /></AssistantGate>,
                    },
                    {
                        value: 'behavior',
                        label: t('kbSettingsTabBehavior'),
                        icon: <SlidersHorizontal aria-hidden="true" />,
                        keywords: [...kbSettingsKeywords('behavior', t), ...roleNames],
                        // The RAG configuration is not here: it is the topic card's
                        // „RAG-Settings" (system admins).
                        content: (
                            <AssistantGate store={assistant}>
                                <BehaviorSection footerSlot={editingRole ? footerSlot : null} onSubViewChange={setRoleEditorOpen} onEditorDirtyChange={setRoleEditorDirty} />
                            </AssistantGate>
                        ),
                    },
                    {
                        value: 'roles',
                        label: t('kbSettingsTabRoles'),
                        icon: <Shield aria-hidden="true" />,
                        keywords: kbSettingsKeywords('roles', t),
                        content: (
                            <div className="pt-6">
                                <KbRolesRightsTab
                                    flags={flags}
                                    onFlagsChange={onFlagsChange}
                                    onAssignPeople={() => setSection('members')}
                                    // The preview shows the SAVED rights: closing asks about
                                    // unsaved changes first, as any close does.
                                    onPreview={previewable ? (role) => { void requestClose().then((closed) => { if (closed) setKbPreview({ kbId: kb.id, role, ownRole: kbHeldRole(kb), superadmin: kbSuperadminElevated(kb) }); }); } : undefined}
                                />
                            </div>
                        ),
                    },
                    {
                        value: 'members',
                        label: t('members'),
                        icon: <Users aria-hidden="true" />,
                        keywords: kbSettingsKeywords('members', t),
                        content: (
                            <div className="flex flex-col gap-4 pt-6">
                                <Suspense fallback={<Loader2 className="size-5 animate-spin text-on-surface-variant" aria-hidden="true" />}>
                                    <KbMembersPanel
                                        kb={kb}
                                        myRole={kb.myRole ?? 'view'}
                                        roleDrafts={roleDrafts}
                                        onRoleDraftChange={setRoleDraft}
                                        revision={membersRevision}
                                        view={membersView}
                                        onViewChange={setMembersView}
                                        footerSlot={footerSlot}
                                        onMemberCount={setMemberCount}
                                    />
                                </Suspense>
                            </div>
                        ),
                    },
                    ...(hasFeedback ? [{
                        value: 'feedback',
                        label: t('fbTitle'),
                        icon: <MessageSquare aria-hidden="true" />,
                        keywords: kbSettingsKeywords('feedback', t),
                        content: (
                            <Suspense fallback={<Loader2 className="mt-6 size-5 animate-spin text-on-surface-variant" aria-hidden="true" />}>
                                <FeedbackSection kbId={kb.id} footerSlot={footerSlot} onOpenSection={openSection} onClose={() => void requestClose()} />
                            </Suspense>
                        ),
                    }] : []),
                    {
                        value: 'publication',
                        label: t('pubTitle'),
                        icon: <Globe aria-hidden="true" />,
                        keywords: kbSettingsKeywords('publication', t),
                        content: (
                            <Suspense fallback={<Loader2 className="mt-6 size-5 animate-spin text-on-surface-variant" aria-hidden="true" />}>
                                <PublicationSection kbId={kb.id} footerSlot={footerSlot} onOpenSection={openSection} onClose={() => void requestClose()} />
                            </Suspense>
                        ),
                    },
                    {
                        value: 'versions',
                        label: t('asstVersions'),
                        icon: <History aria-hidden="true" />,
                        // „v12": every version number up to the newest.
                        keywords: [...kbSettingsKeywords('versions', t), ...Array.from({ length: assistant.version }, (_, i) => `v${i + 1}`)],
                        content: <AssistantGate store={assistant}><VersionHistorySection /></AssistantGate>,
                    },
                ]}
                // Versionsverlauf has no footer: nothing there is a draft.
                footer={section === 'versions' ? undefined : addingMembers || editingRole || ownFooter ? (
                    <div ref={setFooterSlot} className={editingRole ? 'flex w-full flex-col gap-3 sm:flex-row sm:items-center sm:justify-between' : ownFooter ? 'flex w-full flex-col-reverse gap-2 sm:flex-row sm:items-center sm:justify-end' : 'ml-auto flex flex-col-reverse gap-2 sm:flex-row sm:justify-end'} />
                ) : (
                    <>
                        <div className="flex items-center gap-3">
                            {section === 'behavior' && (
                                <Button variant="ghost-destructive" onClick={() => void run(assistant.resetBehavior)} disabled={saving || assistant.status !== 'ready'}>
                                    <Trash2 size={16} aria-hidden="true" />
                                    {t('delete')}
                                </Button>
                            )}
                            <span
                                className={`flex items-center gap-2 text-sm ${failed ? 'text-error' : unsaved ? 'text-on-surface' : 'text-on-surface-variant'}`}
                                role={failed ? 'alert' : 'status'}
                                aria-live="polite"
                            >
                                {unsaved && <span aria-hidden="true" className="size-2 rounded-full bg-warning" />}
                                {unsaved ? t('asstUnsaved') : statusText}
                                {status === 'error' && assistant.saveError === 'conflict' && (
                                    <Button variant="link" size="sm" className="px-0" onClick={() => { setStatus('idle'); assistant.retry(); }}>{t('asstReload')}</Button>
                                )}
                            </span>
                        </div>
                        <div className="flex gap-2">
                            <Button variant="outline" onClick={() => void requestClose()} disabled={saving}>{t('cancel')}</Button>
                            <Button onClick={trySave} disabled={!anyDirty || saving}>
                                {saving
                                    ? <Loader2 size={16} className="animate-spin" aria-hidden="true" />
                                    : <Check size={16} aria-hidden="true" />}
                                {t('save')}
                            </Button>
                        </div>
                    </>
                )}
            />
        </AssistantSettingsContext.Provider>
    );
}
