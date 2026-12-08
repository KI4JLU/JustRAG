import { lazy, Suspense, useEffect } from 'react';
import { useAuth } from '../../contexts/AuthContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { UserSettingsModal } from '../settings/UserSettingsModal';
import { setSettingsDialogOpen, setSettingsDialogTab, useSettingsDialog } from '../../hooks/settingsDialog';
import { setAdminDialogOpen, setAdminDialogSection, stripAdminDialog, useAdminDialog } from '../../hooks/adminDialog';

// The admin console and its tabs load only when it is opened.
const AdminUI = lazy(() => import('../admin/AdminUI'));

/**
 * The two account dialogs that live in a URL parameter: the settings window
 * (`?settings=`) and, for system admins, the admin console (`?admin=`).
 *
 * Mounted once by AppChrome, beside the shell and not inside the sidebar:
 * below lg the sidebar is a drawer that is not mounted while closed, so a
 * link carrying one of the parameters would open nothing until the drawer
 * was opened.
 */
export function AppAccountDialogs() {
    const settingsDialog = useSettingsDialog();
    const adminDialog = useAdminDialog();
    const { user } = useAuth();
    const { agentChatEnabled, onEditGlobalKb, onOpenRagSettings } = useAppNav();
    const isSystemAdmin = user?.role === 'admin' || user?.role === 'superadmin';
    // `?admin=` is for system admins: for anyone else it is ignored and taken off the URL.
    useEffect(() => {
        if (user && !isSystemAdmin && adminDialog.open) stripAdminDialog();
    }, [user, isSystemAdmin, adminDialog.open]);

    return (
        <>
            <UserSettingsModal agentChatEnabled={agentChatEnabled} open={settingsDialog.open} onOpenChange={setSettingsDialogOpen} tab={settingsDialog.tab} onTabChange={setSettingsDialogTab} />
            {/* Mounted only while open: it fetches its section's data on mount. */}
            {isSystemAdmin && user && adminDialog.open && (
                <Suspense fallback={null}>
                    <AdminUI
                        open
                        onOpenChange={setAdminDialogOpen}
                        section={adminDialog.section}
                        onSectionChange={setAdminDialogSection}
                        user={user}
                        onEditGlobalKb={onEditGlobalKb}
                        onOpenRagSettings={onOpenRagSettings}
                    />
                </Suspense>
            )}
        </>
    );
}
