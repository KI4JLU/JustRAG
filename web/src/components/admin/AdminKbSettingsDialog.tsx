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
 * open. Closing tells the app (`onTopicSettingsEdited`), so the KB lists and
 * an open topic re-read what was saved here.
 */
export function AdminKbSettingsDialog({ kbId, onClose, onChanged }: AdminKbSettingsDialogProps) {
    const { t } = useTheme();
    const toast = useToast();
    const { user } = useAuth();
    const nav = useOptionalAppNav();
    const [kb, setKb] = useState<KnowledgeBase | null>(null);
    const [flags, setFlags] = useState<KbSourceFlags>(() => sourceFlagsOf(null));
    // Read through refs so `update` keeps one identity: the assistant store depends on it.
    const onChangedRef = useRef(onChanged);
    const onCloseRef = useRef(onClose);
    useEffect(() => { onChangedRef.current = onChanged; onCloseRef.current = onClose; });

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
                setFlags(sourceFlagsOf(res.data));
            })
            .catch((err: unknown) => {
                if (cancelled) return;
                toast.error(userErrorMessage(err, t, { fallbackKey: 'settingsUpdateError' }));
                onCloseRef.current();
            });
        return () => { cancelled = true; };
    }, [kbId, t, toast, user?.role, user?.id]);

    // `syncFlags`: a permission save takes the server's flags as the new draft;
    // any other save keeps the draft, so an unsaved permission edit survives it.
    const patchKb = useCallback(async (data: Record<string, unknown>, syncFlags = false): Promise<boolean> => {
        try {
            const res = await axios.patch<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`, data);
            setKb(res.data);
            if (syncFlags) setFlags(sourceFlagsOf(res.data));
            onChangedRef.current?.(res.data);
            return true;
        } catch (err: unknown) {
            console.error('Failed to update KB settings:', err);
            toast.error(t('settingsUpdateError'));
            return false;
        }
    }, [kbId, t, toast]);
    const update = useCallback((data: Record<string, unknown>) => patchKb(data), [patchKb]);

    if (!kb) return null;
    const saved = sourceFlagsOf(kb);
    return (
        <KbSettingsDialog
            kb={kb}
            flags={flags}
            onFlagsChange={setFlags}
            dirty={sourceFlagsPatch(saved, flags) !== null}
            onSave={async () => {
                const patch = sourceFlagsPatch(saved, flags);
                return patch ? patchKb(patch, true) : true;
            }}
            onUpdateKb={update}
            onClose={() => {
                nav?.onTopicSettingsEdited?.(kbId);
                onClose();
            }}
            previewable={false}
        />
    );
}
