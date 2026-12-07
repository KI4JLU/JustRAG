import { Globe, Info, Users } from 'lucide-react';
import { Badge, DialogTitle } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { adminNames } from './topicPeople';
import type { KbCatalogEntry, KbCategory } from '../../types';
import { JoinDialog, type JoinView } from '../shell/JoinDialog';
import { StartGlow, TitleCard } from '../kbSettings/assistant/StartPageParts';

interface TopicJoinDialogProps {
    /** The public topic to join; `null` closes the dialog. */
    entry: KbCatalogEntry | null;
    category: KbCategory | null;
    busy: boolean;
    onJoin: () => void;
    onClose: () => void;
}


/** „n Mitglieder": everyone with a membership in the topic. */
export function TopicMembersBadge({ count }: { count?: number }) {
    const { t, language } = useTheme();
    if (count === undefined) return null;
    return (
        <Badge>
            <Users size={12} aria-hidden="true" />
            {count === 1 ? t('topicOneMember') : t('topicNMembers').replace('{n}', count.toLocaleString(language))}
        </Badge>
    );
}

/** Who is behind the topic: its creator and its admins, each line only when known. */
function TopicPeople({ createdBy, admins }: { createdBy?: string | null; admins: string[] }) {
    const { t } = useTheme();
    if (!createdBy && admins.length === 0) return null;
    return (
        <dl className="flex flex-wrap justify-center gap-x-4 gap-y-1 text-sm text-on-surface-variant">
            {createdBy && (
                <div className="flex gap-1">
                    <dt>{t('topicCreatedBy')}</dt>
                    <dd className="m-0 font-medium text-on-surface">{createdBy}</dd>
                </div>
            )}
            {admins.length > 0 && (
                <div className="flex gap-1">
                    <dt>{t('topicAdministeredBy')}</dt>
                    <dd className="m-0 font-medium text-on-surface">{adminNames(admins, t)}</dd>
                </div>
            )}
        </dl>
    );
}

/**
 * A public topic the person has not joined, opened from „Entdecken": its title block as the
 * start page shows it and what joining means. Joining opens the topic; closing leaves it as it was.
 */
export function TopicJoinDialog({ entry, category, busy, onJoin, onClose }: TopicJoinDialogProps) {
    const { t } = useTheme();
    const view: JoinView | null = entry && {
        status: 'invite',
        hasAccess: false,
        onOpen: onJoin,
        openLabel: t('joinTopic'),
        eyebrow: (
            <span className="flex flex-wrap items-center gap-2">
                <Badge tone="primary"><Globe className="size-3.5" aria-hidden="true" />{t('topicJoinDialogEyebrow')}</Badge>
                <TopicMembersBadge count={entry.memberCount} />
            </span>
        ),
        acceptLabel: t('joinTopic'),
        declineLabel: t('cancel'),
        row: {
            tone: 'tint',
            glyph: <Info />,
            title: t('topicJoinDialogTitle'),
            text: t('topicJoinDialogText'),
        },
        decoration: <StartGlow category={category} />,
        header: (
            <>
                <DialogTitle className="sr-only">{entry.name}</DialogTitle>
                <TitleCard
                    title={entry.name}
                    category={category}
                    description={entry.description?.trim() || t('kbHeaderDefault')}
                    fileCount={entry.fileCount}
                    asOf={entry.lastIngestedAt ?? undefined}
                />
                <TopicPeople createdBy={entry.createdBy} admins={entry.admins ?? []} />
            </>
        ),
    };
    return <JoinDialog view={view} busy={busy} onAccept={onJoin} onClose={onClose} describeByRow />;
}
