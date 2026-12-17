import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { Inbox, Info } from 'lucide-react';
import {
    Alert, Badge, Button, Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, IconTile, Item, ItemActions, ItemContent,
    ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle, SegmentedControl,
} from '@ki4jlu/design-system';
import { Globe } from 'lucide-react';
import { useTheme } from '../../../contexts/ThemeContext';
import { useToast } from '../../../contexts/ToastContext';
import { fetchQueue, isOpenStatus, type QueueItem } from '../../../publication/api';
import { Stars } from '../../publication/parts';
import { fill, formatAverage, formatDate, statusLabel, statusTone, withRoles } from '../../../publication/format';
import { ProposalDetail } from './ProposalDetail';

/**
 * Admin-Einstellungen › Freigaben: the topics proposed for publication. Open
 * ones (submitted, in review, expert review running) and decided ones, with
 * the live checkup summary and the group's rating per row; a row opens the
 * proposal (ProposalDetail), where it is accepted, declined or sent to experts.
 * The queue is paged by the server (50 rows, „Mehr laden" for the next page),
 * open and decided alike, so every open proposal the badge counts is
 * reachable.
 */
export function ApprovalsSection({ footerSlot, onCountChange, onDetailChange }: {
    footerSlot: HTMLElement | null;
    onCountChange: () => void;
    /** A proposal is open (its actions take the dialog's footer) or not. */
    onDetailChange: (open: boolean) => void;
}) {
    const { t } = useTheme();
    const toast = useToast();
    const [state, setState] = useState<'open' | 'decided'>('open');
    const [items, setItems] = useState<QueueItem[] | null>(null);
    const [nextCursor, setNextCursor] = useState<string | undefined>();
    const [loadingMore, setLoadingMore] = useState(false);
    const [failed, setFailed] = useState(false);
    const [openId, setOpenId] = useState<string | null>(null);
    // A response lands only while its load is the current one (filter switch, retry).
    const generation = useRef(0);

    const load = useCallback(() => {
        const gen = ++generation.current;
        // A „Mehr laden" of the previous load never reaches its own reset
        // (its generation is gone), so the first-page load clears it.
        setLoadingMore(false);
        setFailed(false);
        setItems(null);
        setNextCursor(undefined);
        fetchQueue(state).then((page) => {
            if (gen !== generation.current) return;
            setItems(page.items);
            setNextCursor(page.nextCursor);
        }, () => { if (gen === generation.current) setFailed(true); });
    }, [state]);

    const loadMore = () => {
        if (!nextCursor || loadingMore) return;
        const gen = generation.current;
        setLoadingMore(true);
        fetchQueue(state, nextCursor).then((page) => {
            if (gen !== generation.current) return;
            setItems((prev) => [...(prev ?? []), ...page.items]);
            setNextCursor(page.nextCursor);
        }, () => { if (gen === generation.current) toast.error(t('apprLoadFailed')); })
            .finally(() => { if (gen === generation.current) setLoadingMore(false); });
    };
    useEffect(load, [load]);
    useEffect(() => { onDetailChange(openId !== null); }, [openId, onDetailChange]);

    if (openId) {
        return (
            <ProposalDetail
                id={openId}
                footerSlot={footerSlot}
                onBack={() => { setOpenId(null); load(); onCountChange(); }}
            />
        );
    }

    return (
        <div className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="m-0 max-w-prose text-sm text-on-surface-variant">{t('apprIntro')}</p>
                <SegmentedControl
                    aria-label={t('apprFilter')}
                    value={state}
                    onValueChange={(v) => setState(v as 'open' | 'decided')}
                    options={[{ value: 'open', label: t('apprOpen') }, { value: 'decided', label: t('apprDecided') }]}
                />
            </div>
            {failed && (
                <Alert tone="warning" icon={<Info />}>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('apprLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={load}>{t('asstRetry')}</Button>
                    </span>
                </Alert>
            )}
            {!failed && items === null && (
                <ItemGroup variant="card" aria-busy="true">{[0, 1, 2].map((i) => <ItemSkeleton key={i} media lines={2} />)}</ItemGroup>
            )}
            {items && items.length === 0 && (
                <Empty>
                    <EmptyHeader>
                        <EmptyMedia variant="icon"><Inbox aria-hidden="true" /></EmptyMedia>
                        <EmptyTitle>{t(state === 'open' ? 'apprEmptyOpenTitle' : 'apprEmptyDecidedTitle')}</EmptyTitle>
                        <EmptyDescription>{withRoles(t, state === 'open' ? 'apprEmptyOpen' : 'apprEmptyDecided')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            )}
            {items && items.length > 0 && (
                <ItemGroup variant="card" role="list">
                    {items.map((p) => <ApprovalRow key={p.id} p={p} onOpen={setOpenId} />)}
                </ItemGroup>
            )}
            {items && nextCursor && (
                <Button variant="outline" className="self-start" onClick={loadMore} disabled={loadingMore}>{t('fbLoadMore')}</Button>
            )}
            {items && state === 'open' && items.some((p) => !p.checkup.ready) && (
                <p className="m-0 flex items-center gap-2 text-sm text-on-surface-variant">
                    <Info className="size-3.5 shrink-0" aria-hidden="true" />{t('apprLiveCriteria')}
                </p>
            )}
        </div>
    );
}

/** One row of the queue; memoised, so loading the next page renders only the new rows. */
const ApprovalRow = memo(function ApprovalRow({ p, onOpen }: { p: QueueItem; onOpen: (id: string) => void }) {
    const { t, language } = useTheme();
    return (
        <Item role="listitem" size="sm">
            <ItemMedia><IconTile tone="tint" size="sm"><Globe aria-hidden="true" /></IconTile></ItemMedia>
            <ItemContent>
                <ItemTitle className="w-full flex-wrap">
                    <span>{p.kbName}</span>
                    <Badge tone={statusTone(p.status)}>{statusLabel(p.status, t)}</Badge>
                </ItemTitle>
                <ItemDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span>
                        {[
                            p.proposedBy?.name ? fill(t('apprBy'), { name: p.proposedBy.name }) : null,
                            formatDate(p.createdAt, language),
                            p.reviewCount > 0 ? fill(t('apprReviews'), { n: p.reviewsSubmitted, total: p.reviewCount }) : null,
                            p.decidedAt ? fill(t('apprDecidedOn'), { date: formatDate(p.decidedAt, language) }) : null,
                        ].filter(Boolean).join(' · ')}
                    </span>
                    {isOpenStatus(p.status) && (
                        <>
                            <Badge tone={p.checkup.ready ? 'success' : 'warning'}>{fill(t('apprCriteria'), { met: p.checkup.met, total: p.checkup.total })}</Badge>
                            {p.checkup.rating.count > 0 && (
                                <span className="inline-flex items-center gap-1">
                                    <Stars value={p.checkup.rating.average} size={12} />
                                    {fill(t('apprRating'), { avg: formatAverage(p.checkup.rating.average, language), n: p.checkup.rating.count })}
                                </span>
                            )}
                        </>
                    )}
                </ItemDescription>
            </ItemContent>
            <ItemActions>
                <Button variant="outline" size="sm" onClick={() => onOpen(p.id)}>{t('apprOpenProposal')}</Button>
            </ItemActions>
        </Item>
    );
});
