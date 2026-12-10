import type { ReactNode } from 'react';
import { CircleAlert, Eye, Loader2, Pencil, ShieldCheck, Star } from 'lucide-react';
import { Button, DialogTitle } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { InvitePreview } from '../../hooks/useJoinInvite';
import { StartGlow, TitleCard, TitleCardFrame } from '../kbSettings/assistant/StartPageParts';
import { JoinDialog, type JoinRow, type JoinView } from './JoinDialog';

const ROLE_KEYS: Record<string, string> = {
    view: 'kbRoleView',
    edit: 'kbRoleEdit',
    admin: 'kbRoleAdmin',
    owner: 'kbRoleOwner',
};

/** What a role lets the joiner do, as the invitation explains it: a title and a text per role. */
const ACCESS_KEYS: Record<string, { title: string; text: string }> = {
    view: { title: 'joinInviteRoleViewTitle', text: 'joinInviteRoleViewText' },
    edit: { title: 'joinInviteRoleEditTitle', text: 'joinInviteRoleEditText' },
    admin: { title: 'joinInviteRoleAdminTitle', text: 'joinInviteRoleAdminText' },
};

function RoleGlyph({ role }: { role: string }) {
    if (role === 'admin') return <ShieldCheck />;
    if (role === 'edit') return <Pencil />;
    return <Eye />;
}

export interface JoinInviteDialogProps {
    invite: InvitePreview | null;
    busy: boolean;
    onAccept: () => void;
    onClose: () => void;
    onAddFavorite: () => void;
    onOpenKb: () => void;
    onJoinPublic: () => void;
}

/**
 * What a knowledge-base invite link means for the person who opened it, by `status`
 * (developer mockups „Einladung", „Bereits Mitglied", „Link zurückgezogen", 23.11.2026): the
 * topic's title block as its start page shows it (glow, category, documents, description, role)
 * and the topic's own wording. The dialog itself is `JoinDialog`.
 *
 * - `invite`: the access the link grants.
 * - `member`: the link changes nothing; offers to save the topic as a favorite, so they need no
 *   link to find it again.
 * - `revoked`: the invitation ended. Without access only the name shows; with access (a
 *   published public topic) the topic still opens.
 */
export function JoinInviteDialog({ invite, busy, onAccept, onClose, onAddFavorite, onOpenKb, onJoinPublic }: JoinInviteDialogProps) {
    const { t } = useTheme();
    const roleLabel = (role: string) => t(ROLE_KEYS[role] ?? 'kbRoleView');

    let view: JoinView | null = null;
    if (invite) {
        const kb = invite.kbName ?? '';
        // A revoked link shows a non-member nothing about the topic but its name.
        const details = invite.status !== 'revoked' || invite.role !== '';

        let row: JoinRow;
        let memberAction: ReactNode = null;
        if (invite.status === 'invite') {
            const linkRole = invite.linkRole ?? 'view';
            const keys = ACCESS_KEYS[linkRole] ?? ACCESS_KEYS.view;
            row = {
                tone: 'tint',
                glyph: <RoleGlyph role={linkRole} />,
                title: t(keys.title),
                // The section by its current name, should it be renamed.
                text: t(keys.text).replace('{section}', t('sharedTopics')),
                meta: t('joinInviteRoleMeta').replace('{role}', roleLabel(linkRole)),
            };
        } else if (invite.status === 'member') {
            const savable = !!invite.kbId && !!invite.role;
            row = {
                tone: 'warning',
                glyph: <Star />,
                title: t('joinInviteMemberTitle').replace('{role}', roleLabel(invite.role)),
                text: savable
                    ? `${t('joinInviteMemberText')} ${t(invite.isFavorite ? 'joinInviteMemberIsFavorite' : 'joinInviteMemberFavoriteHint')}`
                    : t('joinInviteMemberText'),
            };
            memberAction = (
                <>
                    {savable && !invite.isFavorite && (
                        <Button type="button" variant="outline" onClick={onAddFavorite} disabled={busy}>
                            {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Star aria-hidden="true" />}
                            {t('joinInviteAddFavorite')}
                        </Button>
                    )}
                    {invite.canJoin && !invite.inOverview && (
                        <Button type="button" variant="outline" onClick={onJoinPublic} disabled={busy}>
                            {t('joinTopic')}
                        </Button>
                    )}
                </>
            );
        } else {
            row = {
                tone: 'caution',
                glyph: <CircleAlert />,
                title: t('joinInviteRevokedTitle'),
                text: t('joinInviteRevokedText'),
            };
        }

        view = {
            status: invite.status,
            hasAccess: !!invite.role,
            onOpen: onOpenKb,
            openLabel: t('joinInviteOpen'),
            row,
            memberAction,
            memberLabel: invite.inOverview ? undefined : t('joinInviteEyebrowAccess'),
            decoration: details ? <StartGlow category={invite.category} /> : null,
            header: (
                <>
                    <DialogTitle className="sr-only">{t('joinInviteTitle').replace('{kb}', kb)}</DialogTitle>
                    {details ? (
                        <TitleCard
                            title={kb}
                            category={invite.category ?? null}
                            role={invite.roleName || undefined}
                            description={invite.description ?? ''}
                            fileCount={invite.fileCount}
                            asOf={invite.lastIngestedAt ?? undefined}
                        />
                    ) : (
                        <TitleCardFrame>
                            <h2 className="m-0 text-center text-2xl font-semibold leading-tight text-balance break-words text-on-surface sm:text-3xl">{kb}</h2>
                            <p className="m-0 mt-2 text-center text-sm text-outline">{t('joinInviteRevokedNoDetails')}</p>
                        </TitleCardFrame>
                    )}
                </>
            ),
        };
    }

    return <JoinDialog view={view} busy={busy} onAccept={onAccept} onClose={onClose} describeByRow />;
}
