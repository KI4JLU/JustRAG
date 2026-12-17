import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { FileText, Info, Lock, MessageSquare, Search, Star, ThumbsDown, ThumbsUp } from 'lucide-react';
import {
    Badge, Button, Card, Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, FilterChips, IconTile, Item, ItemActions,
    ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle, Alert,
} from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { useToast } from '../../../contexts/ToastContext';
import { FooterActions } from '../../admin/FooterActions';
import type { KbSettingsSection } from '../../../types';
import {
    fetchFeedbackItems, fetchFeedbackSummary, resolveFeedback,
    type FeedbackItem, type FeedbackState, type FeedbackSummary,
} from '../../../publication/api';
import { RatingBars, Stars } from '../../publication/parts';
import { fill, formatAverage, formatDate, withRoles } from '../../../publication/format';
import { FeedbackDetail } from './FeedbackDetail';
import { useTopicEntryState } from '../../../hooks/useTopicSettings';

interface Props {
    kbId: string;
    footerSlot: HTMLElement | null;
    onOpenSection: (s: KbSettingsSection) => void;
    onClose: () => void;
}

/**
 * Thema-Einstellungen › Feedback: how the topic's group rated it and what
 * their feedback says, so the owner and KB admins can act on it. The head sums
 * up (rating, answer feedback, open items) and names the sources that keep
 * showing up in negatively rated answers; the list below is worked off item by
 * item (FeedbackDetail). Nobody here learns who gave a feedback.
 */
export function FeedbackSection({ kbId, footerSlot, onOpenSection, onClose }: Props) {
    const { t, language } = useTheme();
    const toast = useToast();
    const [summary, setSummary] = useState<FeedbackSummary | null>(null);
    // The filter and the open item live in the history entry: back from a chat
    // copy opened in an item returns to the same list with that item open.
    const [state, setState] = useTopicEntryState<FeedbackState>('feedbackFilter', 'open');
    const [items, setItems] = useState<FeedbackItem[] | null>(null);
    // The cursor of the next page (null on the last one) and whether that
    // page is being fetched: one request per cursor, the button disabled
    // meanwhile, so a double click cannot append a page twice.
    const [nextCursor, setNextCursor] = useState<string | null>(null);
    const [loadingMore, setLoadingMore] = useState(false);
    const moreInFlight = useRef<string | null>(null);
    const [failed, setFailed] = useState(false);
    const [openItem, setOpenItem] = useTopicEntryState<string | null>('feedbackItem', null);
    // Items whose quick dismissal is on its way: one request per item (the
    // ref blocks a double click at once), the row's button disabled meanwhile.
    const dismissingRef = useRef(new Set<string>());
    const [dismissing, setDismissing] = useState<ReadonlySet<string>>(() => new Set());
    // Every load (topic, filter, retry, back from an item) starts a new
    // generation; a response — „Mehr laden" included — lands only while its
    // generation is still the current one, so a slow answer for the previous
    // filter or topic never overwrites the list on screen.
    const generation = useRef(0);

    const load = useCallback(() => {
        const gen = ++generation.current;
        moreInFlight.current = null;
        setLoadingMore(false);
        setFailed(false);
        setItems(null);
        setNextCursor(null);
        Promise.all([fetchFeedbackSummary(kbId), fetchFeedbackItems(kbId, state)]).then(([s, page]) => {
            if (gen !== generation.current) return;
            setSummary(s);
            setItems(page.items);
            setNextCursor(page.nextCursor ?? null);
        }, () => { if (gen === generation.current) setFailed(true); });
    }, [kbId, state]);
    useEffect(load, [load]);
    // The load of the topic and filter on screen now. A mutation that
    // finishes after a filter or topic switch refreshes through this, never
    // through the load its own render captured (which would bring the old
    // filter back under a fresh generation).
    const loadCurrent = useRef(load);
    useEffect(() => { loadCurrent.current = load; }, [load]);

    const loadMore = () => {
        const cursor = nextCursor;
        if (!cursor || moreInFlight.current === cursor) return;
        moreInFlight.current = cursor;
        setLoadingMore(true);
        const gen = generation.current;
        fetchFeedbackItems(kbId, state, cursor).then((page) => {
            if (gen !== generation.current) return;
            setItems((prev) => [...(prev ?? []), ...page.items]);
            setNextCursor(page.nextCursor ?? null);
        }, () => { if (gen === generation.current) toast.error(t('fbLoadFailed')); }).finally(() => {
            if (gen !== generation.current) return;
            moreInFlight.current = null;
            setLoadingMore(false);
        });
    };

    const quickDismiss = useCallback(async (id: string) => {
        if (dismissingRef.current.has(id)) return;
        dismissingRef.current.add(id);
        setDismissing(new Set(dismissingRef.current));
        try {
            await resolveFeedback(kbId, { itemIds: [id], action: 'no_change', note: '', notify: false });
            loadCurrent.current();
        } catch {
            toast.error(t('fbResolveFailed'));
        } finally {
            dismissingRef.current.delete(id);
            setDismissing(new Set(dismissingRef.current));
        }
    }, [kbId, t, toast]);

    if (openItem) {
        return (
            <FeedbackDetail
                kbId={kbId}
                itemId={openItem}
                footerSlot={footerSlot}
                onBack={() => { setOpenItem(null); loadCurrent.current(); }}
                onOpenSection={onOpenSection}
            />
        );
    }

    if (failed) {
        return (
            <div className="pt-6">
                <Alert tone="warning" icon={<Info />}>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('fbLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={load}>{t('asstRetry')}</Button>
                    </span>
                </Alert>
            </div>
        );
    }

    const answersTotal = summary ? summary.answers.positive + summary.answers.negative : 0;
    const positiveShare = summary && answersTotal > 0 ? Math.round((summary.answers.positive / answersTotal) * 100) : null;

    return (
        <div className="@container flex flex-col gap-6 pt-6">
            <div className="grid grid-cols-1 gap-3 @xl:grid-cols-2 @4xl:grid-cols-[1.2fr_1fr_1fr_1fr]" aria-busy={!summary}>
                <Card className="flex items-center gap-4 p-4">
                    <div className="flex flex-col gap-1">
                        <span className="text-sm text-on-surface-variant">{t('fbTopicRating')}</span>
                        {summary && summary.rating.count > 0 ? (
                            <>
                                <span className="text-stat-lg text-on-surface">
                                    {formatAverage(summary.rating.average, language)}
                                    <span className="ml-1 text-sm font-medium text-on-surface-variant">{t('fbOfFive')}</span>
                                </span>
                                <Stars value={summary.rating.average} />
                                <span className="text-label-sm text-on-surface-variant">{fill(t(summary.rating.count === 1 ? 'fbRatingsOne' : 'fbRatingsMany'), { n: summary.rating.count })}</span>
                            </>
                        ) : (
                            <span className="text-sm text-on-surface">{summary ? t('fbNoRatings') : '…'}</span>
                        )}
                    </div>
                    {summary && summary.rating.count > 0 && <RatingBars rating={summary.rating} />}
                </Card>
                <Card className="flex flex-col gap-1 p-4">
                    <span className="text-sm text-on-surface-variant">{t('fbAnswerFeedback')}</span>
                    <span className="text-stat-lg text-on-surface">
                        {positiveShare === null ? '–' : `${positiveShare} %`}
                        {positiveShare !== null && <span className="ml-1 text-sm font-medium text-on-surface-variant">{t('fbPositive')}</span>}
                    </span>
                    {summary && (
                        <span className="text-label-sm text-on-surface-variant">
                            {fill(t('fbAnswerCounts'), { pos: summary.answers.positive, neg: summary.answers.negative, c: summary.answers.withComment })}
                        </span>
                    )}
                </Card>
                <Card className="flex flex-col gap-1 p-4" data-testid="fb-usage">
                    <span className="text-sm text-on-surface-variant">{t('fbUsage')}</span>
                    <span className="text-stat-lg text-on-surface">
                        {summary?.usage?.chats ?? '–'}
                        {summary?.usage && <span className="ml-1 text-sm font-medium text-on-surface-variant">{t(summary.usage.chats === 1 ? 'fbUsageChatsOne' : 'fbUsageChatsMany')}</span>}
                    </span>
                    {summary?.usage && (
                        <span className="text-label-sm text-on-surface-variant">
                            {fill(t(summary.usage.messages === 1 ? 'fbUsageMessagesOne' : 'fbUsageMessagesMany'), { n: summary.usage.messages })}
                        </span>
                    )}
                </Card>
                <Card className="flex flex-col gap-1 p-4">
                    <span className="text-sm text-on-surface-variant">{t('fbOpenItems')}</span>
                    <span className="text-stat-lg text-on-surface">{summary?.open ?? '–'}</span>
                    {summary && summary.overdue > 0 && (
                        <span className="text-label-sm text-error">{fill(t('fbOverdue'), { n: summary.overdue, days: summary.thresholds.maxOpenDays })}</span>
                    )}
                </Card>
            </div>

            {summary && (summary.causes.length > 0 || summary.unsupported > 0) && (
                <section className="flex flex-col gap-2" aria-labelledby="fb-causes">
                    <h3 id="fb-causes" className="m-0 flex flex-wrap items-baseline gap-x-2 text-base font-semibold text-on-surface">
                        {t('fbCauses')}
                        <span className="text-sm font-normal text-on-surface-variant">{t('fbCausesHint')}</span>
                    </h3>
                    <ItemGroup variant="card">
                        {summary.causes.map((c) => (
                            <Item key={c.fileId} size="sm">
                                <ItemMedia><IconTile tone="warning" size="sm"><FileText aria-hidden="true" /></IconTile></ItemMedia>
                                <ItemContent>
                                    <ItemTitle>{c.fileName || t('fbUnknownSource')}</ItemTitle>
                                    <ItemDescription>
                                        {[
                                            fill(t('fbCauseNegative'), { n: c.negative }),
                                            c.outdated > 0 ? fill(t('fbCauseOutdated'), { n: c.outdated }) : null,
                                            c.importedAt ? fill(t('fbCauseImported'), { date: formatDate(c.importedAt, language) }) : null,
                                        ].filter(Boolean).join(' · ')}
                                    </ItemDescription>
                                </ItemContent>
                            </Item>
                        ))}
                        {summary.unsupported > 0 && (
                            <Item size="sm">
                                <ItemMedia><IconTile tone="warning" size="sm"><Search aria-hidden="true" /></IconTile></ItemMedia>
                                <ItemContent>
                                    <ItemTitle>{t('fbUnsupported')}</ItemTitle>
                                    <ItemDescription>{fill(t(summary.unsupported === 1 ? 'fbUnsupportedOne' : 'fbUnsupportedMany'), { n: summary.unsupported })}</ItemDescription>
                                </ItemContent>
                            </Item>
                        )}
                    </ItemGroup>
                    <p className="m-0 text-sm text-on-surface-variant">{t('fbCausesFix')}</p>
                </section>
            )}

            <section className="flex flex-col gap-2" aria-labelledby="fb-items">
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 id="fb-items" className="m-0 text-base font-semibold text-on-surface">{t('fbItems')}</h3>
                    <FilterChips
                        aria-label={t('fbItemsFilter')}
                        value={state}
                        onValueChange={(v) => setState(v as FeedbackState)}
                        options={[
                            { value: 'open', label: t('fbStateOpen'), count: summary?.open },
                            { value: 'resolved', label: t('fbStateResolved') },
                            { value: 'positive', label: t('fbStatePositive') },
                            { value: 'all', label: t('fbStateAll') },
                        ]}
                    />
                </div>
                {items === null ? (
                    <ItemGroup variant="card" aria-busy="true">{[0, 1, 2].map((i) => <ItemSkeleton key={i} media lines={2} />)}</ItemGroup>
                ) : items.length === 0 ? (
                    <Empty>
                        <EmptyHeader>
                            <EmptyMedia variant="icon"><MessageSquare aria-hidden="true" /></EmptyMedia>
                            <EmptyTitle>{t(state === 'open' ? 'fbEmptyOpenTitle' : 'fbEmptyTitle')}</EmptyTitle>
                            <EmptyDescription>{t(state === 'open' ? 'fbEmptyOpen' : 'fbEmpty')}</EmptyDescription>
                        </EmptyHeader>
                    </Empty>
                ) : (
                    <>
                        <ItemGroup variant="card" role="list">
                            {items.map((item) => (
                                <FeedbackRow key={item.id} item={item} dismissing={dismissing.has(item.id)} onOpen={setOpenItem} onDismiss={quickDismiss} />
                            ))}
                        </ItemGroup>
                        {nextCursor && (
                            <Button variant="outline" className="self-start" onClick={loadMore} disabled={loadingMore}>
                                {t('fbLoadMore')}
                            </Button>
                        )}
                    </>
                )}
            </section>

            <FooterActions slot={footerSlot}>
                <span className="mr-auto self-center text-sm text-on-surface-variant">{withRoles(t, 'fbFooterPrivacy')}</span>
                <Button variant="outline" onClick={onClose}>{t('close')}</Button>
            </FooterActions>
        </div>
    );
}

/** One item of the list; memoised with stable callbacks, so a change to one item re-renders that row only. */
const FeedbackRow = memo(function FeedbackRow({ item, dismissing, onOpen, onDismiss }: {
    item: FeedbackItem;
    dismissing: boolean;
    onOpen: (id: string) => void;
    onDismiss: (id: string) => Promise<void>;
}) {
    const { t, language } = useTheme();
    const icon = item.kind === 'rating'
        ? <IconTile tone="warning" size="sm"><Star aria-hidden="true" /></IconTile>
        : item.rating === 'positive'
            ? <IconTile tone="success" size="sm"><ThumbsUp aria-hidden="true" /></IconTile>
            : <IconTile tone="error" size="sm"><ThumbsDown aria-hidden="true" /></IconTile>;
    const title = item.comment
        ? `„${item.comment}“`
        : item.kind === 'rating' ? fill(t('fbRatingNoComment'), { n: item.stars ?? 0 }) : t(item.rating === 'positive' ? 'fbHelpfulNoComment' : 'fbUnhelpfulNoComment');
    return (
        <Item role="listitem" size="sm" className="[contain-intrinsic-size:auto_4.5rem] [content-visibility:auto]">
            <ItemMedia>{icon}</ItemMedia>
            <ItemContent>
                <ItemTitle className="w-full">
                    <span className="line-clamp-2 min-w-0">{title}</span>
                </ItemTitle>
                <ItemDescription className="flex flex-wrap items-center gap-1.5">
                    {item.kind === 'rating' && item.stars !== undefined && (
                        <>
                            <Stars value={item.stars} size={12} />
                            <span className="sr-only">{fill(t('fbStarsSr'), { n: item.stars })}</span>
                            <Badge tone="neutral">{t('fbTopicRatingBadge')}</Badge>
                        </>
                    )}
                    {item.reason && <Badge tone="warning">{t(`feedbackReason_${item.reason}`)}</Badge>}
                    {item.kind === 'answer' && !item.shared && (
                        <Badge tone="neutral"><Lock className="size-3" aria-hidden="true" />{t('fbNotShared')}</Badge>
                    )}
                    {item.resolution && <Badge tone="success">{t(`fbAction_${item.resolution}`)}</Badge>}
                    <span>
                        {[
                            item.question ? fill(t('fbQuestionPrefix'), { q: item.question.length > 80 ? `${item.question.slice(0, 80)}…` : item.question }) : null,
                            formatDate(item.createdAt, language),
                            item.overdue ? t('fbOverdueShort') : null,
                        ].filter(Boolean).join(' · ')}
                    </span>
                </ItemDescription>
            </ItemContent>
            <ItemActions>
                {item.open && <Button variant="ghost" size="sm" disabled={dismissing} onClick={() => void onDismiss(item.id)}>{t('fbDismiss')}</Button>}
                <Button variant="outline" size="sm" onClick={() => onOpen(item.id)}>{t('fbOpen')}</Button>
            </ItemActions>
        </Item>
    );
});
