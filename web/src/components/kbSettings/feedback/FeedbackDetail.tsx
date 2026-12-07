import { useCallback, useEffect, useState } from 'react';
import { Copy, FileText, Info, Loader2, RefreshCw, SlidersHorizontal, ThumbsDown, ThumbsUp } from 'lucide-react';
import {
    Badge, Button, Card, Checkbox, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, IconTile,
    Item, ItemActions, Markdown, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle, Alert, SubViewHeader, Textarea,
    FilterChips,
} from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { useToast } from '../../../contexts/ToastContext';
import { FooterActions } from '../../admin/FooterActions';
import type { KbSettingsSection } from '../../../types';
import {
    RESOLUTION_ACTIONS, fetchFeedbackItem, resolveIds, fetchTopicSnapshot, resolveFeedback, type FeedbackItemDetail, type ResolutionAction,
} from '../../../publication/api';
import { ChatCopyDialog } from '../../publication/ChatCopyDialog';
import { Stars } from '../../publication/parts';
import { fill, formatDate } from '../../../publication/format';

interface Props {
    kbId: string;
    itemId: string;
    footerSlot: HTMLElement | null;
    onBack: () => void;
    onOpenSection: (s: KbSettingsSection) => void;
}

/**
 * One feedback item: what was asked and answered (only when the person who
 * gave it agreed), the sources the answer cited with how answers citing them
 * were rated, the feedback itself and what the owner can do about it. Closed
 * with „Als erledigt markieren" (ResolveDialog) or without a change.
 */
export function FeedbackDetail({ kbId, itemId, footerSlot, onBack, onOpenSection }: Props) {
    const { t, language } = useTheme();
    const toast = useToast();
    const [item, setItem] = useState<FeedbackItemDetail | null>(null);
    const [failed, setFailed] = useState(false);
    const [resolving, setResolving] = useState(false);
    const [copyOpen, setCopyOpen] = useState(false);
    const loadCopy = useCallback((signal: AbortSignal) => fetchTopicSnapshot(kbId, itemId, signal), [kbId, itemId]);
    const [busy, setBusy] = useState(false);

    const load = useCallback(() => {
        setFailed(false);
        fetchFeedbackItem(kbId, itemId).then(setItem, () => setFailed(true));
    }, [kbId, itemId]);
    useEffect(load, [load]);

    const title = !item ? t('fbDetail')
        : item.kind === 'rating' ? fill(t('fbDetailRatingTitle'), { n: item.stars ?? 0 })
            : item.rating === 'positive' ? t('fbDetailHelpful')
                : item.reason ? fill(t('fbDetailUnhelpfulReason'), { reason: t(`feedbackReason_${item.reason}`) }) : t('fbDetailUnhelpful');

    const closeWithoutChange = async () => {
        if (!item) return;
        setBusy(true);
        try {
            await resolveFeedback(kbId, { itemIds: [item.id], action: 'no_change', note: '', notify: false });
            onBack();
        } catch {
            toast.error(t('fbResolveFailed'));
        } finally {
            setBusy(false);
        }
    };

    const copyQuestion = () => {
        if (!item?.question) return;
        void navigator.clipboard.writeText(item.question).then(() => toast.success(t('fbQuestionCopied')), () => toast.error(t('fbCopyFailed')));
    };

    return (
        <div className="@container flex flex-col gap-5 pt-6">
            <SubViewHeader
                title={title}
                back={{ trail: [t('fbTitle'), item ? fill(t('fbDetailFrom'), { date: formatDate(item.createdAt, language) }) : t('fbDetail')], onClick: onBack }}
            />
            {failed && (
                <Alert tone="warning" icon={<Info />}>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('fbLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={load}>{t('asstRetry')}</Button>
                    </span>
                </Alert>
            )}
            {!item && !failed && <ItemGroup variant="card" aria-busy="true"><ItemSkeleton lines={3} /><ItemSkeleton lines={2} /></ItemGroup>}
            {item && (
                <div className="grid grid-cols-1 gap-5 @3xl:grid-cols-[1.35fr_1fr]">
                    <div className="flex min-w-0 flex-col gap-4">
                        {item.snapshot && (
                            <Card className="flex flex-col items-start gap-3 p-4">
                                <p className="m-0 text-sm text-on-surface">{[
                                    fill(t('feedbackSnapshotSummary'), {
                                        q: item.snapshot.questions, a: item.snapshot.answers, s: item.snapshot.sources,
                                        date: formatDate(item.snapshot.createdAt, language),
                                    }),
                                    item.snapshot.settingsVersion === undefined ? t('feedbackSnapshotNoVersion')
                                        : fill(t('feedbackSnapshotVersion'), { v: item.snapshot.settingsVersion }),
                                ].join(' · ')}</p>
                                <Button variant="outline" onClick={() => setCopyOpen(true)}>{t('feedbackOpenCopy')}</Button>
                                {copyOpen && <ChatCopyDialog load={loadCopy} onClose={() => setCopyOpen(false)} />}
                            </Card>
                        )}
                        {item.kind === 'answer' && !item.snapshot && (
                            <section className="flex flex-col gap-2" aria-labelledby="fb-qa">
                                <h3 id="fb-qa" className="m-0 flex flex-wrap items-baseline gap-x-2 text-base font-semibold text-on-surface">
                                    {t('fbQuestionAnswer')}
                                    <span className="text-sm font-normal text-on-surface-variant">{item.shared ? t('fbSharedConsent') : t('fbNotSharedHint')}</span>
                                </h3>
                                {item.shared && (
                                    <Card className="flex flex-col gap-3 p-4 text-sm">
                                        {item.question && <p className="m-0 self-end rounded-2xl bg-surface-container-high px-3 py-2 text-on-surface">{item.question}</p>}
                                        {item.answer && (
                                            <div className="max-h-96 overflow-y-auto">
                                                <Markdown>{item.answer}</Markdown>
                                            </div>
                                        )}
                                        {item.settingsVersion !== undefined && (
                                            <span className="text-label-sm text-on-surface-variant">{fill(t('fbAnsweredUnder'), { v: item.settingsVersion })}</span>
                                        )}
                                    </Card>
                                )}
                            </section>
                        )}
                        {item.sources && item.sources.length > 0 && (
                            <section className="flex flex-col gap-2" aria-labelledby="fb-sources">
                                <h3 id="fb-sources" className="m-0 text-base font-semibold text-on-surface">{t('fbCitedSources')}</h3>
                                <ItemGroup variant="card">
                                    {item.sources.map((s) => (
                                        <Item key={`${s.index}-${s.fileId}`} size="sm">
                                            <ItemMedia><IconTile tone={s.negative > s.positive ? 'warning' : 'neutral'} size="sm"><FileText aria-hidden="true" /></IconTile></ItemMedia>
                                            <ItemContent>
                                                <ItemTitle>{`[${s.index}] ${s.fileName}${s.pages?.length ? `, ${fill(t('fbPage'), { p: s.pages.join(', ') })}` : ''}`}</ItemTitle>
                                                <ItemDescription>
                                                    {[
                                                        fill(t('fbSourceStats'), { neg: s.negative, pos: s.positive }),
                                                        s.importedAt ? fill(t('fbCauseImported'), { date: formatDate(s.importedAt, language) }) : null,
                                                    ].filter(Boolean).join(' · ')}
                                                </ItemDescription>
                                            </ItemContent>
                                        </Item>
                                    ))}
                                </ItemGroup>
                            </section>
                        )}
                    </div>

                    <div className="flex min-w-0 flex-col gap-4">
                        <section className="flex flex-col gap-2" aria-labelledby="fb-given">
                            <h3 id="fb-given" className="m-0 text-base font-semibold text-on-surface">{t('fbFeedback')}</h3>
                            <Card className="flex flex-col gap-2 p-4">
                                <span className="flex flex-wrap items-center gap-1.5">
                                    {item.kind === 'rating' && item.stars !== undefined && (
                                        <>
                                            <Stars value={item.stars} />
                                            <span className="sr-only">{fill(t('fbStarsSr'), { n: item.stars })}</span>
                                        </>
                                    )}
                                    {item.kind === 'answer' && (
                                        <Badge tone={item.rating === 'positive' ? 'success' : 'error'}>
                                            {item.rating === 'positive' ? <ThumbsUp className="size-3" aria-hidden="true" /> : <ThumbsDown className="size-3" aria-hidden="true" />}
                                            {t(item.rating === 'positive' ? 'helpfulAnswer' : 'unhelpfulAnswer')}
                                        </Badge>
                                    )}
                                    {item.reason && <Badge tone="warning">{t(`feedbackReason_${item.reason}`)}</Badge>}
                                    {item.resolution && <Badge tone="success">{t(`fbAction_${item.resolution}`)}</Badge>}
                                </span>
                                <p className="m-0 text-sm text-on-surface">{item.comment ? `„${item.comment}“` : t('fbNoComment')}</p>
                                <span className="text-label-sm text-on-surface-variant">
                                    {item.reporterName || t('fbAnonymous')}
                                </span>
                                {item.relatedOpen.length > 0 && (
                                    <span className="text-label-sm text-on-surface-variant">
                                        {fill(t(item.relatedOpen.length === 1 ? 'fbRelatedOne' : 'fbRelatedMany'), { n: item.relatedOpen.length })}
                                    </span>
                                )}
                            </Card>
                        </section>
                        {item.open && (
                            <section className="flex flex-col gap-2" aria-labelledby="fb-todo">
                                <h3 id="fb-todo" className="m-0 text-base font-semibold text-on-surface">{t('fbWhatToDo')}</h3>
                                <ItemGroup variant="card">
                                    <Item size="sm">
                                        <ItemMedia><IconTile tone="tint" size="sm"><RefreshCw aria-hidden="true" /></IconTile></ItemMedia>
                                        <ItemContent>
                                            <ItemTitle>{t('fbDoSource')}</ItemTitle>
                                            <ItemDescription>{t('fbDoSourceHint')}</ItemDescription>
                                        </ItemContent>
                                    </Item>
                                    <Item size="sm">
                                        <ItemMedia><IconTile tone="tint" size="sm"><SlidersHorizontal aria-hidden="true" /></IconTile></ItemMedia>
                                        <ItemContent>
                                            <ItemTitle>{t('fbDoRule')}</ItemTitle>
                                            <ItemDescription>{t('fbDoRuleHint')}</ItemDescription>
                                        </ItemContent>
                                        <ItemActions>
                                            <Button variant="link" size="sm" className="px-0" onClick={() => onOpenSection('behavior')}>{t('kbSettingsTabBehavior')}</Button>
                                        </ItemActions>
                                    </Item>
                                    {item.question && (
                                        <Item size="sm">
                                            <ItemMedia><IconTile tone="tint" size="sm"><Copy aria-hidden="true" /></IconTile></ItemMedia>
                                            <ItemContent>
                                                <ItemTitle>{t('fbDoRetest')}</ItemTitle>
                                                <ItemDescription>{t('fbDoRetestHint')}</ItemDescription>
                                            </ItemContent>
                                            <ItemActions>
                                                <Button variant="link" size="sm" className="px-0" onClick={copyQuestion}>{t('fbCopyQuestion')}</Button>
                                            </ItemActions>
                                        </Item>
                                    )}
                                </ItemGroup>
                            </section>
                        )}
                    </div>
                </div>
            )}

            <FooterActions slot={footerSlot}>
                {item?.open && (
                    <Button variant="outline" className="sm:mr-auto" onClick={() => void closeWithoutChange()} disabled={busy}>
                        {t('fbCloseWithoutChange')}
                    </Button>
                )}
                <Button variant="outline" onClick={onBack}>{t('back')}</Button>
                {item?.open && <Button onClick={() => setResolving(true)} disabled={busy}>{t('fbMarkDone')}</Button>}
            </FooterActions>

            {item && resolving && (
                <ResolveDialog
                    kbId={kbId}
                    item={item}
                    onClose={() => setResolving(false)}
                    onDone={() => { setResolving(false); onBack(); }}
                />
            )}
        </div>
    );
}

const MAX_NOTE = 1000;

/** „Rückmeldung erledigen": what changed, the related items, telling the people. */
export function ResolveDialog({ kbId, item, onClose, onDone }: { kbId: string; item: FeedbackItemDetail; onClose: () => void; onDone: () => void }) {
    const { t } = useTheme();
    const toast = useToast();
    const [action, setAction] = useState<ResolutionAction>(item.reason === 'outdated' || item.reason === 'wrong_source' ? 'source_updated' : 'other');
    const [withRelated, setWithRelated] = useState(item.relatedOpen.length > 0);
    const [notify, setNotify] = useState(true);
    const [note, setNote] = useState('');
    const [busy, setBusy] = useState(false);
    const ids = resolveIds(item, withRelated);
    const relatedCount = resolveIds(item, true).length - 1;

    const submit = async () => {
        setBusy(true);
        try {
            const r = await resolveFeedback(kbId, { itemIds: ids, action, note: note.trim(), notify });
            toast.success(fill(t(r.resolved === 1 ? 'fbResolvedOne' : 'fbResolvedMany'), { n: r.resolved }));
            onDone();
        } catch {
            toast.error(t('fbResolveFailed'));
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(o) => { if (!o && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')}>
                <DialogHeader>
                    <DialogTitle>{t('fbResolveTitle')}</DialogTitle>
                    <DialogDescription>{t('fbResolveDescription')}</DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-4">
                    <div className="flex flex-col gap-2">
                        <span id="fb-action" className="text-sm font-semibold text-on-surface">{t('fbResolveWhat')}</span>
                        <FilterChips
                            aria-labelledby="fb-action"
                            value={action}
                            onValueChange={(v) => setAction(v as ResolutionAction)}
                            options={RESOLUTION_ACTIONS.map((a) => ({ value: a, label: t(`fbAction_${a}`) }))}
                        />
                    </div>
                    {item.relatedOpen.length > 0 && (
                        <label className="flex items-start gap-2 text-sm text-on-surface">
                            <Checkbox checked={withRelated} onCheckedChange={(v) => setWithRelated(v === true)} className="mt-0.5" />
                            {fill(t(relatedCount === 1 ? 'fbResolveRelatedOne' : 'fbResolveRelatedMany'), { n: relatedCount })}
                        </label>
                    )}
                    <label className="flex items-start gap-2 text-sm text-on-surface">
                        <Checkbox checked={notify} onCheckedChange={(v) => setNotify(v === true)} className="mt-0.5" />
                        <span className="flex flex-col gap-0.5">
                            {t('fbResolveNotify')}
                            <span className="text-xs text-on-surface-variant">{t('fbResolveNotifyHint')}</span>
                        </span>
                    </label>
                    {notify && (
                        <Textarea aria-label={t('fbResolveNote')} placeholder={t('fbResolveNotePlaceholder')} rows={2} maxLength={MAX_NOTE} value={note} onChange={(e) => setNote(e.target.value)} />
                    )}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('cancel')}</Button>
                    <Button onClick={() => void submit()} disabled={busy}>
                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}
                        {fill(t(ids.length === 1 ? 'fbResolveSubmitOne' : 'fbResolveSubmitMany'), { n: ids.length })}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
