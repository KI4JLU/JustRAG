import { BookOpen, CircleAlert, Eye, Pencil, ShieldCheck } from 'lucide-react';
import { Button, DialogDescription, DialogTitle } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { GlossaryInvitePreview } from '../translator/types';
import { GLOSSARY_ROLE_LABEL_KEY } from '../translator/glossarySharingConfig';
import { JoinDialog, type JoinRow, type JoinView } from './JoinDialog';

/** What a role lets the joiner do, as the invitation explains it. */
const ACCESS_TEXT_KEYS: Record<string, string> = {
    viewer: 'joinGlossaryAccessViewer',
    editor: 'joinGlossaryAccessEditor',
    admin: 'joinGlossaryAccessAdmin',
};

function RoleGlyph({ role }: { role: string }) {
    if (role === 'admin') return <ShieldCheck />;
    if (role === 'editor') return <Pencil />;
    return <Eye />;
}

export interface JoinGlossaryDialogProps {
    invite: GlossaryInvitePreview | null;
    busy: boolean;
    onAccept: () => void;
    onClose: () => void;
    onOpen: () => void;
}

/**
 * What a glossary invite link means for the person who opened it, by `status`: the glossary's
 * name and description and the glossary's own wording. The dialog itself is `JoinDialog`, the
 * same one the knowledge-base link uses.
 *
 * - `invite`: the role the link grants.
 * - `member`: the link changes nothing (a link never changes a membership); opens the translator.
 * - `revoked`: the invitation ended; someone who already has access can still open the translator.
 */
export function JoinGlossaryDialog({ invite, busy, onAccept, onClose, onOpen }: JoinGlossaryDialogProps) {
    const { t } = useTheme();
    const roleLabel = (role: string) => t(GLOSSARY_ROLE_LABEL_KEY[role as keyof typeof GLOSSARY_ROLE_LABEL_KEY] ?? 'kbRoleView');

    let view: JoinView | null = null;
    if (invite) {
        // A revoked link shows a non-member nothing about the glossary but its name.
        const details = invite.status !== 'revoked' || invite.role !== '';

        let row: JoinRow;
        if (invite.status === 'invite') {
            const linkRole = invite.linkRole ?? 'viewer';
            row = {
                tone: 'tint',
                glyph: <RoleGlyph role={linkRole} />,
                title: t('joinGlossaryAccessTitle').replace('{role}', roleLabel(linkRole)),
                text: t(ACCESS_TEXT_KEYS[linkRole] ?? 'joinGlossaryAccessViewer'),
            };
        } else if (invite.status === 'member') {
            row = {
                tone: 'warning',
                glyph: <BookOpen />,
                title: t('joinGlossaryMemberTitle').replace('{role}', roleLabel(invite.role)),
                text: t('joinGlossaryMemberText'),
            };
        } else {
            row = {
                tone: 'caution',
                glyph: <CircleAlert />,
                title: t('joinInviteRevokedTitle'),
                text: t('joinGlossaryRevokedText'),
            };
        }

        view = {
            status: invite.status,
            hasAccess: !!invite.role,
            onOpen,
            openLabel: t('joinGlossaryOpen'),
            row,
            memberAction: <Button type="button" variant="outline" onClick={onClose}>{t('close')}</Button>,
            header: (
                <>
                    <DialogTitle className="text-center text-2xl break-words">{invite.glossaryName}</DialogTitle>
                    <DialogDescription className="text-center">
                        {details && invite.description ? invite.description : t(details ? 'joinGlossaryIntro' : 'joinGlossaryRevokedNoDetails')}
                    </DialogDescription>
                </>
            ),
        };
    }

    return <JoinDialog view={view} busy={busy} onAccept={onAccept} onClose={onClose} />;
}
