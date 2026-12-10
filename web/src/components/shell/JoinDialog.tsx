import { useId, useState, type ReactNode } from 'react';
import { Check, Link2Off, Loader2, Mail } from 'lucide-react';
import {
    Badge, Button, Dialog, DialogContent, DialogEyebrow, DialogFooter, IconTile,
    Item, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemTitle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

export type JoinStatus = 'invite' | 'member' | 'revoked';

/** The row that says what the link means for the person who opened it. */
export interface JoinRow {
    tone: 'tint' | 'warning' | 'caution';
    glyph: ReactNode;
    title: string;
    /** Plain text; a blank line (`\n\n`) starts a new paragraph. */
    text: string;
    /** A quieter line below the text („Rolle: Leser"). */
    meta?: string;
}

/** What one entity (a topic, a glossary) hands the dialog for its current state. */
export interface JoinView {
    status: JoinStatus;
    /** Opens the entity. Offered once the person has access (`member`, or `revoked` with access). */
    onOpen: () => void;
    /** Label of the open action. */
    openLabel: string;
    /** A second row below `row` (a public topic: what joining means, below the role it grants). */
    extraRow?: JoinRow;
    /** Whether a `revoked` link still leaves the person with access to the entity. */
    hasAccess: boolean;
    /** The row for the current status. */
    row: JoinRow;
    /**
     * The entity's title block. It carries the dialog's `DialogTitle` (visible or screen-reader
     * only), which is why the caller builds it.
     */
    header: ReactNode;
    /** Decoration painted behind the content (the topic's glow). */
    decoration?: ReactNode;
    /** The action left of „Öffnen" for `member`; without it only „Öffnen" shows. */
    memberAction?: ReactNode;
    /** A caller with access through a system role may have no membership. */
    memberLabel?: string;
    /** `invite` without a link (joining a public topic): own badge and button labels. */
    eyebrow?: ReactNode;
    acceptLabel?: string;
    declineLabel?: string;
}

export interface JoinDialogProps {
    /** The view to show; `null` closes the dialog (its last content stays while it animates out). */
    view: JoinView | null;
    busy: boolean;
    onAccept: () => void;
    onClose: () => void;
    /** `true`: the row describes the dialog (`aria-describedby`); `false`: the header does. */
    describeByRow?: boolean;
}

/**
 * What an invite link means for the person who opened it, by `status`: a status badge on the
 * close button's line, the entity's title block, one row saying what the link means, and the
 * actions. Which entity it is (topic, glossary), its wording and its title block come from the
 * caller; the status machine, the badge and the buttons are the same for all of them.
 *
 * - `invite`: only „Beitreten" joins; „Ablehnen" (or closing) leaves everything as it was.
 * - `member`: the link changes nothing; offers the entity's own action and opens it.
 * - `revoked`: the invitation ended; with access the entity still opens.
 */
export function JoinDialog({ view, busy, onAccept, onClose, describeByRow = false }: JoinDialogProps) {
    const { t } = useTheme();
    const rowId = useId();
    // The content stays while the dialog animates out.
    const [shown, setShown] = useState(view);
    if (view && view !== shown) setShown(view);

    const spinner = busy && <Loader2 className="animate-spin" aria-hidden="true" />;

    let eyebrow: ReactNode = null;
    let actions: ReactNode = null;
    if (shown?.status === 'invite') {
        eyebrow = shown.eyebrow ?? <Badge tone="primary"><Mail className="size-3.5" aria-hidden="true" />{t('joinInviteEyebrowInvite')}</Badge>;
        actions = (
            <>
                <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                    {shown.declineLabel ?? t('joinInviteDecline')}
                </Button>
                <Button type="button" onClick={onAccept} disabled={busy}>
                    {spinner}
                    {shown.acceptLabel ?? t('joinInviteAccept')}
                </Button>
            </>
        );
    } else if (shown?.status === 'member') {
        eyebrow = <Badge tone="success"><Check className="size-3.5" aria-hidden="true" />{shown.memberLabel ?? t('joinInviteEyebrowMember')}</Badge>;
        actions = (
            <>
                {shown.memberAction}
                <Button type="button" onClick={shown.onOpen} disabled={busy}>{shown.openLabel}</Button>
            </>
        );
    } else if (shown?.status === 'revoked') {
        eyebrow = <Badge tone="caution"><Link2Off className="size-3.5" aria-hidden="true" />{t('joinInviteEyebrowRevoked')}</Badge>;
        actions = shown.hasAccess ? (
            <>
                <Button type="button" variant="outline" onClick={onClose}>{t('close')}</Button>
                <Button type="button" onClick={shown.onOpen}>{shown.openLabel}</Button>
            </>
        ) : (
            <Button type="button" onClick={onClose}>{t('close')}</Button>
        );
    }

    return (
        <Dialog open={view !== null} onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
            <DialogContent
                closeLabel={t('close')}
                // Only an explicit id: passing undefined would wipe the description the dialog
                // links on its own (the glossary's DialogDescription).
                {...(describeByRow && shown ? { 'aria-describedby': rowId } : {})}
                size="lg"
            >
                {shown?.decoration}
                <DialogEyebrow>{eyebrow}</DialogEyebrow>
                {shown?.header}
                {shown && (
                    <ItemGroup className="mt-2 gap-2">
                        <JoinRowItem row={shown.row} descriptionId={rowId} />
                        {shown.extraRow && <JoinRowItem row={shown.extraRow} />}
                    </ItemGroup>
                )}
                <DialogFooter layout="fill" className="mt-2">{actions}</DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** One row: its glyph, title, text and the quieter meta line. */
function JoinRowItem({ row, descriptionId }: { row: JoinRow; descriptionId?: string }) {
    return (
        <Item variant="muted">
            <ItemMedia>
                <IconTile tone={row.tone} size="lg">{row.glyph}</IconTile>
            </ItemMedia>
            <ItemContent>
                <ItemTitle>{row.title}</ItemTitle>
                <ItemDescription id={descriptionId} className="line-clamp-none whitespace-pre-line">{row.text}</ItemDescription>
                {row.meta && <ItemDescription className="text-outline">{row.meta}</ItemDescription>}
            </ItemContent>
        </Item>
    );
}
