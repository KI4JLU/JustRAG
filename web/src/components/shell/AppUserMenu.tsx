import {
    DropdownMenuItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger,
    SidebarUserMenu,
} from '@ki4jlu/design-system';
import {
    Accessibility, Bell, ExternalLink, FileText, LifeBuoy, LogOut, Settings, Shield, ShieldCheck, Sparkles, User,
} from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { openSettingsDialog } from '../../hooks/settingsDialog';
import { openAdminDialog } from '../../hooks/adminDialog';
import { roleLabel } from '../../utils/roleLabel';
import { useOptionalNotifications } from '../../notifications/notificationsContextValue';

/**
 * The user menu of every sidebar (AppChrome's pages and the topic view):
 * account actions, „Benachrichtigungen" (the page, with the unread count),
 * „Einstellungen" and, for system admins, „Admin-Einstellungen" (both open
 * a dialog that AppAccountDialogs renders), and „Hilfe" with the legal
 * pages. Before „Hilfe" those were linked only from the login
 * page's footer, so a signed-in user had no way to reach them.
 */
export function AppUserMenu() {
    const { t } = useTheme();
    const { user, logout } = useAuth();
    const { onViewProfile, onViewNotifications, onViewLegal } = useAppNav();
    // Outside a NotificationsProvider (shell stories) the item has no count.
    const unread = useOptionalNotifications()?.unread?.count ?? 0;
    const isSystemAdmin = user?.role === 'admin' || user?.role === 'superadmin';

    return (
        <SidebarUserMenu
            initials={(user?.username ?? '').slice(0, 2).toUpperCase()}
            name={`@${user?.username}`}
            role={roleLabel(user?.role, t)}
        >
            <DropdownMenuItem
                onSelect={() => {
                    // After the menu's own close, as for „Einstellungen".
                    setTimeout(onViewProfile, 0);
                }}
            >
                <User size={16} aria-hidden="true" />
                {t('profile')}
            </DropdownMenuItem>
            {onViewNotifications && (
                <DropdownMenuItem onSelect={() => setTimeout(onViewNotifications, 0)}>
                    <Bell size={16} aria-hidden="true" />
                    {t('notifications')}
                    {unread > 0 && (
                        <span className="ml-auto text-label-sm tabular-nums text-on-surface-variant">
                            {unread > 99 ? '99+' : unread}
                        </span>
                    )}
                </DropdownMenuItem>
            )}
            {/* The ONLY route into the admin UI (KI-782). */}
            {isSystemAdmin && (
                <DropdownMenuItem
                    onSelect={() => {
                        // After the menu's own close, as for „Einstellungen".
                        setTimeout(() => openAdminDialog(), 0);
                    }}
                >
                    <Shield size={16} aria-hidden="true" />
                    {t('adminSettings')}
                </DropdownMenuItem>
            )}
            <DropdownMenuItem
                onSelect={() => {
                    // After the menu's own close: Radix hands focus back to the
                    // trigger first, then the dialog takes it.
                    setTimeout(() => openSettingsDialog(), 0);
                }}
            >
                <Settings size={16} aria-hidden="true" />
                {t('settings')}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuSub>
                <DropdownMenuSubTrigger>
                    <LifeBuoy size={16} aria-hidden="true" />
                    {t('help')}
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="min-w-56">
                    {/* The operator's imprint is an external page (imprintUrl),
                        the other three are the app's own legal views. */}
                    <DropdownMenuItem asChild>
                        <a href={t('imprintUrl')} target="_blank" rel="noopener noreferrer">
                            <FileText size={16} aria-hidden="true" />
                            {t('imprint')}
                            <ExternalLink className="ml-auto !size-3.5 text-on-surface-variant" aria-hidden="true" />
                        </a>
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onViewLegal('terms')}>
                        <FileText size={16} aria-hidden="true" />
                        {t('termsOfUse')}
                        <ExternalLink className="ml-auto !size-3.5 text-on-surface-variant" aria-hidden="true" />
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onViewLegal('privacy')}>
                        <ShieldCheck size={16} aria-hidden="true" />
                        {t('privacyPolicy')}
                        <ExternalLink className="ml-auto !size-3.5 text-on-surface-variant" aria-hidden="true" />
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onViewLegal('accessibility')}>
                        <Accessibility size={16} aria-hidden="true" />
                        {t('accessibility')}
                        <ExternalLink className="ml-auto !size-3.5 text-on-surface-variant" aria-hidden="true" />
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onViewLegal('changelog')}>
                        <Sparkles size={16} aria-hidden="true" />
                        {t('whatsNew')}
                        <ExternalLink className="ml-auto !size-3.5 text-on-surface-variant" aria-hidden="true" />
                    </DropdownMenuItem>
                </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuItem variant="destructive" onSelect={logout}>
                <LogOut size={16} aria-hidden="true" />
                {t('logout')}
            </DropdownMenuItem>
        </SidebarUserMenu>
    );
}
