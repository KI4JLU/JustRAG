import { useCallback, useEffect, useRef, useState } from 'react';
import { Eye, EyeOff, Megaphone, Pencil, Trash2 } from 'lucide-react';
import {
    ActionMenu, Badge, Button, Card, Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, IconTile,
    Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemTitle, Skeleton,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useOptionalSiteConfigs } from '../../contexts/AuthContext';
import { deleteAnnouncement, fetchAnnouncementHistory, setAnnouncementPublished, type PastAnnouncement } from '../../notifications/api';
import { useModalContext } from '../../contexts/ModalContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import { AnnouncementEditDialog } from './AnnouncementEditDialog';
import { notificationCopy } from '../../notifications/notificationCopy';
import { appNameFrom } from '../../utils/appName';
import { formatDate } from '../../utils/dates';
import { SITE_CONFIG_UPDATED_EVENT } from '../../utils/siteConfigEvents';
import { TONE_LABEL_KEYS } from './systemNoticeLabels';
import { SYSTEM_NOTICE_TONES, type SystemNoticeTone } from '../../utils/systemNotice';
import { notificationVisual } from '../notifications/notificationVisuals';

type Status = 'loading' | 'ready' | 'error';

/**
 * Systemmeldung → „Frühere Ankündigungen": what went into everyone's feed —
 * the saved system notices and the release entries — newest first (GET
 * /api/admin/announcements). Per entry: date, title and text as users read
 * them, how many users got it and, while the entries exist (90 days), how
 * many read it. Reloads after a save, which may have added one. Each entry's
 * menu edits it in place (announcements only), withdraws it from every feed
 * or publishes it again, and deletes it (after a confirmation).
 * It sits inside the notice editor's form: every button is `type="button"`,
 * or a click would save (and publish) the draft.
 */
export function AnnouncementHistory() {
    const { t, language } = useTheme();
    const siteConfigs = useOptionalSiteConfigs();
    const [items, setItems] = useState<PastAnnouncement[]>([]);
    const [next, setNext] = useState<string | undefined>();
    const [status, setStatus] = useState<Status>('loading');
    const [loadingMore, setLoadingMore] = useState(false);
    const [moreFailed, setMoreFailed] = useState(false);
    const generation = useRef(0);

    const load = useCallback(() => {
        const gen = ++generation.current;
        fetchAnnouncementHistory().then(
            (page) => {
                if (gen !== generation.current) return;
                setItems(page.items);
                setNext(page.nextCursor);
                setStatus('ready');
            },
            () => { if (gen === generation.current) setStatus('error'); },
        );
    }, []);

    // A reload: the old cursor belongs to the old first page, so no „Ältere
    // laden“ from it while the new one loads.
    const reload = useCallback(() => {
        setNext(undefined);
        setLoadingMore(false);
        setMoreFailed(false);
        load();
    }, [load]);

    useEffect(() => {
        load();
        // A saved notice may have added an entry.
        window.addEventListener(SITE_CONFIG_UPDATED_EVENT, reload);
        return () => window.removeEventListener(SITE_CONFIG_UPDATED_EVENT, reload);
    }, [load, reload]);

    const loadMore = () => {
        if (!next || loadingMore) return;
        const gen = generation.current;
        setLoadingMore(true);
        setMoreFailed(false);
        fetchAnnouncementHistory(next).then(
            (page) => {
                if (gen !== generation.current) return;
                setItems((prev) => [...prev, ...page.items.filter((p) => !prev.some((x) => x.id === p.id))]);
                setNext(page.nextCursor);
            },
            () => { if (gen === generation.current) setMoreFailed(true); },
        ).finally(() => { if (gen === generation.current) setLoadingMore(false); });
    };

    const appName = appNameFrom(siteConfigs ?? {}).product;
    const toast = useToast();
    const { showConfirm } = useModalContext();
    const [editing, setEditing] = useState<PastAnnouncement | null>(null);
    const fail = (err: unknown) => toast.error(userErrorMessage(err, t, { fallbackKey: 'announcementActionFailed' }));
    const actions: RowActions = {
        edit: setEditing,
        togglePublished: (a) => {
            setAnnouncementPublished(a.id, a.withdrawn).then(
                () => { toast.success(t(a.withdrawn ? 'announcementPublished' : 'announcementWithdrawn')); reload(); },
                fail,
            );
        },
        remove: async (a) => {
            const ok = await showConfirm(t('announcementDeleteConfirm'), t('announcementDeleteTitle'), {
                tone: 'destructive', confirmLabel: t('announcementDelete'),
            });
            if (!ok) return;
            deleteAnnouncement(a.id).then(() => { toast.success(t('announcementDeleted')); reload(); }, fail);
        },
    };

    return (
        <Card className="flex flex-col gap-4 p-6">
            <div className="flex flex-col gap-1">
                <h3 className="m-0 text-base font-semibold text-on-surface">{t('announcementHistoryTitle')}</h3>
                <p className="m-0 text-sm text-on-surface-variant">{t('announcementHistoryIntro')}</p>
            </div>
            {status === 'loading' ? (
                <div className="flex flex-col gap-3" aria-hidden="true">
                    {[0, 1, 2].map((i) => <Skeleton key={i} className="h-14 w-full" />)}
                </div>
            ) : status === 'error' ? (
                <Empty className="p-6 md:p-6">
                    <EmptyHeader>
                        <EmptyDescription>{t('announcementHistoryLoadFailed')}</EmptyDescription>
                    </EmptyHeader>
                    <Button type="button" variant="outline" onClick={() => { setStatus('loading'); reload(); }}>{t('notifRetry')}</Button>
                </Empty>
            ) : items.length === 0 ? (
                <Empty className="p-6 md:p-6">
                    <EmptyHeader>
                        <EmptyMedia variant="icon"><Megaphone aria-hidden="true" /></EmptyMedia>
                        <EmptyTitle className="text-sm font-semibold">{t('announcementHistoryEmptyTitle')}</EmptyTitle>
                        <EmptyDescription>{t('announcementHistoryEmpty')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            ) : (
                <>
                    <ItemGroup className="gap-0.5">
                        {items.map((a) => (
                            <HistoryRow key={a.id} item={a} appName={appName} language={language} t={t} actions={actions} />
                        ))}
                    </ItemGroup>
                    {moreFailed && <p className="m-0 text-sm text-on-surface-variant">{t('announcementHistoryMoreFailed')}</p>}
                    {next && (
                        <Button type="button" variant="outline" className="self-start" disabled={loadingMore} onClick={loadMore}>
                            {t('announcementHistoryMore')}
                        </Button>
                    )}
                </>
            )}
            {editing && <AnnouncementEditDialog item={editing} onClose={() => setEditing(null)} onSaved={reload} />}
        </Card>
    );
}

interface RowActions {
    edit: (a: PastAnnouncement) => void;
    togglePublished: (a: PastAnnouncement) => void;
    remove: (a: PastAnnouncement) => void;
}

function HistoryRow({ item, appName, language, t, actions }: {
    item: PastAnnouncement;
    appName: string;
    language: 'de' | 'en';
    t: (key: string) => string;
    actions: RowActions;
}) {
    const release = item.type === 'release';
    const visual = notificationVisual(item.type);
    const empty = Object.keys(item.data).length === 0;
    const copy = notificationCopy(
        { id: item.id, type: item.type, category: 'announcements', createdAt: item.createdAt, data: item.data },
        t,
        appName,
    );
    const tone = SYSTEM_NOTICE_TONES.find((x): x is SystemNoticeTone => x === item.data.tone);
    const meta = [
        formatDate(item.createdAt, language),
        item.recipients === null
            ? null
            : t('announcementHistoryRecipients').replace('{n}', String(item.recipients)),
        item.current && item.recipients
            ? t('announcementHistoryRead').replace('{n}', String(item.read))
            : null,
    ].filter(Boolean).join(' · ');

    return (
        <Item role="listitem" size="sm">
            <ItemMedia>
                <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
            </ItemMedia>
            <ItemContent className="min-w-0 gap-0.5">
                <ItemTitle className="w-full flex-wrap">
                    <span className="min-w-0">{empty ? t('announcementHistoryNoContent') : copy.title}</span>
                    {(release || tone) && (
                        <Badge tone="neutral">{release ? t('notifPrefRelease') : t(TONE_LABEL_KEYS[tone!])}</Badge>
                    )}
                    {item.withdrawn && <Badge tone="warning">{t('announcementWithdrawnBadge')}</Badge>}
                </ItemTitle>
                {copy.body && !empty && <ItemDescription className="line-clamp-2">{copy.body}</ItemDescription>}
                <ItemDescription className="text-label-sm">{meta}</ItemDescription>
            </ItemContent>
            <ItemActions>
                <ActionMenu
                    label={`${t('announcementActions')}: ${empty ? t('announcementHistoryNoContent') : copy.title}`}
                    align="end"
                    actions={[
                        ...(release ? [] : [{
                            label: t('announcementEdit'),
                            icon: <Pencil aria-hidden="true" />,
                            onSelect: () => actions.edit(item),
                        }]),
                        {
                            label: item.withdrawn ? t('announcementPublish') : t('announcementWithdraw'),
                            icon: item.withdrawn ? <Eye aria-hidden="true" /> : <EyeOff aria-hidden="true" />,
                            onSelect: () => actions.togglePublished(item),
                        },
                        {
                            label: t('announcementDelete'),
                            icon: <Trash2 aria-hidden="true" />,
                            destructive: true,
                            onSelect: () => actions.remove(item),
                        },
                    ]}
                />
            </ItemActions>
        </Item>
    );
}
