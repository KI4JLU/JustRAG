import { useCallback, useEffect, useRef, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useAuth } from '../../contexts/AuthContext';
import { useOptionalAppNav } from '../../contexts/AppNavContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { KbSourceFlags, KnowledgeBase } from '../../types';
import { canOpenKbTopicSettings } from '../../utils/kbAccess';
import { sourceFlagsOf, sourceFlagsPatch } from '../../utils/kbRoleRights';
import { userErrorMessage } from '../../utils/userErrors';
import { KbSettingsDialog } from '../topics/KbSettingsDialog';

interface AdminKbSettingsDialogProps {
    kbId: string;
    onClose: () => void;
    /** A save changed the topic's row (name, description, …): the list behind can follow. */
    onChanged?: (kb: KnowledgeBase) => void;
}

/**
 * A public topic's „Thema-Einstellungen", opened from the admin console's
 * „Globale Themen" over the console itself: a system admin edits the topic
 * without being one of its members and without leaving the console. The
 * dialog is the topic's own (KbSettingsDialog); the server lets both system
 * roles through (`kbaccess.EffectiveRole`: superadmin → owner, admin on a
 * public topic → admin). An explicit lower membership wins over that, and a
 * running preview of the topic lowers every request, so both are refused up
 * front instead of opening an editor whose saves fail. The role preview stays
 * on the topic: it shows the topic as a member sees it, which needs the topic
 * open. Leaving it — closed, or unmounted with the console by browser Back —
 * tells the app (`onTopicSettingsEdited`), so the KB lists, Discover and an
 * open topic re-read what was saved here.
 *
 * The permission draft holds only the fields the admin changed, laid over the
 * latest server flags: a title save that brings back another admin's change
 * shows it instead of turning it into an unsaved edit.
 */
export function AdminKbSettingsDialog({ kbId, onClose, onChanged }: AdminKbSettingsDialogProps) {
    const { t } = useTheme();
    const toast = useToast();
    const { user } = useAuth();
    const nav = useOptionalAppNav();
    const [kb, setKb] = useState<KnowledgeBase | null>(null);
    const [edits, setEdits] = useState<Partial<KbSourceFlags>>({});
    // Read through refs so `update` keeps one identity: the assistant store depends on it.
    const onChangedRef = useRef(onChanged);
    const onCloseRef = useRef(onClose);
    useEffect(() => { onChangedRef.current = onChanged; onCloseRef.current = onClose; });
    const navRef = useRef(nav);
    useEffect(() => { navRef.current = nav; });
    useEffect(() => () => navRef.current?.onTopicSettingsEdited?.(kbId), [kbId]);

    useEffect(() => {
        let cancelled = false;
        axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`)
            .then(res => {
                if (cancelled) return;
                if (!canOpenKbTopicSettings(res.data, user?.role, user?.id)) {
                    toast.error(t(res.data.previewRole ? 'adminKbEditPreviewActive' : 'adminKbEditMemberRole'));
                    onCloseRef.current();
                    return;
                }
                setKb(res.data);
                setEdits({});
            })
            .catch((err: unknown) => {
                if (cancelled) return;
                toast.error(userErrorMessage(err, t, { fallbackKey: 'settingsUpdateError' }));
                onCloseRef.current();
            });
        return () => { cancelled = true; };
    }, [kbId, t, toast, user?.role, user?.id]);

    // A permission save drops the edits it sent (unless changed again while it ran);
    // any other save keeps them, so an unsaved permission edit survives it.
    const patchKb = useCallback(async (data: Record<string, unknown>): Promise<boolean> => {
        try {
            const res = await axios.patch<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`, data);
            setKb(res.data);
            setEdits(prev => {
                const next = { ...prev };
                for (const [f, v] of Object.entries(data)) if (next[f as keyof KbSourceFlags] === v) delete next[f as keyof KbSourceFlags];
                return next;
            });
            onChangedRef.current?.(res.data);
            return true;
        } catch (err: unknown) {
            console.error('Failed to update KB settings:', err);
            toast.error(t('settingsUpdateError'));
            return false;
        }
    }, [kbId, t, toast]);

    if (!kb) return null;
    const saved = sourceFlagsOf(kb);
    const flags: KbSourceFlags = { ...saved, ...edits };
    const patch = sourceFlagsPatch(saved, flags);
    return (
        <KbSettingsDialog
            kb={kb}
            flags={flags}
            onFlagsChange={(next) => setEdits(sourceFlagsPatch(saved, next) ?? {})}
            dirty={patch !== null}
            onSave={async () => (patch ? patchKb(patch) : true)}
            onUpdateKb={patchKb}
            onClose={onClose}
            previewable={false}
        />
    );
}
