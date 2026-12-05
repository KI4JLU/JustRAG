import { useCallback, useEffect, useState } from 'react';
import { Inbox, Info } from 'lucide-react';
import {
    Alert, Badge, Button, Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, IconTile, Item, ItemActions, ItemContent,
    ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle, SegmentedControl,
} from '@ki4jlu/design-system';
import { Globe } from 'lucide-react';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchQueue, isOpenStatus, type QueueItem } from '../../../publication/api';
import { Stars } from '../../publication/parts';
import { fill, formatAverage, formatDate, statusLabel, statusTone } from '../../../publication/format';
import { ProposalDetail } from './ProposalDetail';

/**
 * Admin-Einstellungen › Freigaben: the topics proposed for publication. Open
 * ones (submitted, in review, expert review running) and decided ones, with
 * the live checkup summary and the group's rating per row; a row opens the
 * proposal (ProposalDetail), where it is accepted, declined or sent to experts.
 */
export function ApprovalsSection({ footerSlot, onCountChange, onDetailChange }: {
    footerSlot: HTMLElement | null;
    onCountChange: () => void;
    /** A proposal is open (its actions take the dialog's footer) or not. */
    onDetailChange: (open: boolean) => void;
}) {
    const { t, language } = useTheme();
    const [state, setState] = useState<'open' | 'decided'>('open');
    const [items, setItems] = useState<QueueItem[] | null>(null);
    const [failed, setFailed] = useState(false);
    const [openId, setOpenId] = useState<string | null>(null);

    const load = useCallback(() => {
        setFailed(false);
        setItems(null);
        fetchQueue(state).then(setItems, () => setFailed(true));
    }, [state]);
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
                        <EmptyDescription>{t(state === 'open' ? 'apprEmptyOpen' : 'apprEmptyDecided')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            )}
            {items && items.length > 0 && (
                <ItemGroup variant="card" role="list">
                    {items.map((p) => (
                        <Item key={p.id} role="listitem" size="sm">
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
                                <Button variant="outline" size="sm" onClick={() => setOpenId(p.id)}>{t('apprOpenProposal')}</Button>
                            </ItemActions>
                        </Item>
                    ))}
                </ItemGroup>
            )}
            {items && state === 'open' && items.some((p) => !p.checkup.ready) && (
                <p className="m-0 flex items-center gap-2 text-sm text-on-surface-variant">
                    <Info className="size-3.5 shrink-0" aria-hidden="true" />{t('apprLiveCriteria')}
                </p>
            )}
        </div>
    );
}
