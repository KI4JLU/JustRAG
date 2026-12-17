import { memo, type ReactNode } from 'react';
import {
    ActionMenu, Badge, Button, CountBadge, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle,
} from '@ki4jlu/design-system';
import { ArrowRight, Check, CircleCheck, CircleDot, Inbox, Telescope } from 'lucide-react';
import { useTheme } from '../../../contexts/ThemeContext';
import { fill, formatDate } from '../../../publication/format';
import type { TechGroup, TechStatus } from '../../../publication/techReports';

/* The status's icon tile: the same glyphs and tones as the tech-report notifications. */
const STATUS_VISUAL: Record<TechStatus, { icon: ReactNode; tone: 'info' | 'success' }> = {
    new: { icon: <Inbox aria-hidden="true" />, tone: 'info' },
    reviewing: { icon: <Telescope aria-hidden="true" />, tone: 'info' },
    resolved: { icon: <CircleCheck aria-hidden="true" />, tone: 'success' },
};

const STATUS_BADGE: Record<TechStatus, 'info' | 'warning' | 'neutral'> = {
    new: 'info',
    reviewing: 'warning',
    resolved: 'neutral',
};

/**
 * One row of „Technische Meldungen", built like a row of the
 * „Benachrichtigungen" page: the icon tile is the read toggle and wears the
 * unread dot, the title opens the report, the line below names kind, topic
 * and model; status, date and the „more" menu sit at the end.
 */
export const TechReportRow = memo(function TechReportRow({ group, onOpen, onSetRead }: {
    group: TechGroup;
    onOpen: (group: TechGroup) => void;
    onSetRead: (group: TechGroup, read: boolean) => void;
}) {
    const { t, language } = useTheme();
    const unread = !group.readAt;
    const visual = STATUS_VISUAL[group.status] ?? STATUS_VISUAL.new;
    const chars = Array.from(group.comment ?? '');
    const title = chars.length ? chars.slice(0, 100).join('') + (chars.length > 100 ? '…' : '') : t('fbNoComment');
    const meta = [t(`techKind_${group.kind}`), group.kbTitle || t('techPersonalChat'), group.model || t('techUnknown')];

    return (
        <Item role="listitem" size="sm" variant={unread ? 'highlight' : 'default'} data-unread={unread || undefined}>
            <ItemMedia>
                <Button
                    variant="ghost"
                    size="icon"
                    className="size-auto p-0 hover:bg-transparent"
                    aria-label={`${t(unread ? 'techMarkRead' : 'techMarkUnread')}: ${title}`}
                    onClick={() => onSetRead(group, unread)}
                >
                    <CountBadge count={0} dot={unread}>
                        <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
                    </CountBadge>
                </Button>
            </ItemMedia>
            <ItemContent>
                <ItemTitle role="heading" aria-level={3} className="block w-full min-w-0">
                    <Button variant="link" className="h-auto w-full min-w-0 justify-start p-0" onClick={() => onOpen(group)}>
                        <span className={`block min-w-0 truncate text-left text-base leading-snug text-on-surface ${unread ? 'font-semibold' : 'font-normal'}`}>
                            {unread && <><span className="sr-only">{`${t('techUnreadState')}:`}</span>{' '}</>}
                            {title}
                        </span>
                    </Button>
                </ItemTitle>
                <ItemDescription className="truncate">
                    {meta.join(' · ')}
                    {group.count > 1 && <> · {fill(t('techReportedTimes'), { n: group.count })}</>}
                </ItemDescription>
            </ItemContent>
            <ItemActions className="gap-2">
                <Badge tone={STATUS_BADGE[group.status] ?? 'neutral'} className="hidden sm:inline-flex">{t(`techStatus_${group.status}`)}</Badge>
                <time dateTime={group.reportedAt} className="text-right text-label-sm text-on-surface-variant">
                    {formatDate(group.reportedAt, language)}
                </time>
                <ActionMenu
                    label={`${t('notifMore')}: ${title}`}
                    align="end"
                    actions={[
                        { label: t('techOpenReport'), icon: <ArrowRight aria-hidden="true" />, onSelect: () => onOpen(group) },
                        {
                            label: t(unread ? 'techMarkRead' : 'techMarkUnread'),
                            icon: unread ? <Check aria-hidden="true" /> : <CircleDot aria-hidden="true" />,
                            onSelect: () => onSetRead(group, unread),
                        },
                    ]}
                />
            </ItemActions>
        </Item>
    );
});
