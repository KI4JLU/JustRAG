import { useCallback, useEffect, useMemo, useState } from 'react';
import axios from 'axios';
import { Check, Info, Loader2, UserPlus, X } from 'lucide-react';
import {
    Alert, Avatar, Badge, Button, Card, ComboboxEmpty, ComboboxItem, ComboboxList, Dialog, DialogContent, DialogDescription, DialogFooter,
    DialogHeader, DialogTitle, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle,
    SegmentedControl, SubViewHeader, Textarea, TokenInput, TokenInputChip,
} from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../../api';
import { useTheme } from '../../../contexts/ThemeContext';
import { useToast } from '../../../contexts/ToastContext';
import { useModalContext } from '../../../contexts/ModalContext';
import { FooterActions } from '../FooterActions';
import {
    acceptProposal, claimProposal, declineProposal, fetchProposal, isOpenStatus, remindReviewer, requestReviews,
    type Checkup, type Proposal,
} from '../../../publication/api';
import { RuleMark, Stars } from '../../publication/parts';
import { fill, formatAverage, formatDate, ruleDetail, ruleLabel, statusLabel, statusTone, withRoles } from '../../../publication/format';

/**
 * One proposal as a system admin decides it: the live checkup with its
 * numbers, the group's use, the proposer's note, the expert reviews and a
 * preview of the „Entdecken" card. Annehmen publishes the topic in one step;
 * Ablehnen needs a reason the owner reads; Fach-Review anfordern asks chosen
 * people to test it (they can read it until their deadline).
 */
export function ProposalDetail({ id, footerSlot, onBack }: { id: string; footerSlot: HTMLElement | null; onBack: () => void }) {
    const { t, language } = useTheme();
    const toast = useToast();
    const { showConfirm } = useModalContext();
    const [data, setData] = useState<{ proposal: Proposal; checkup: Checkup } | null>(null);
    const [failed, setFailed] = useState(false);
    const [busy, setBusy] = useState(false);
    const [declining, setDeclining] = useState(false);
    const [requesting, setRequesting] = useState(false);

    const load = useCallback(() => {
        setFailed(false);
        fetchProposal(id).then(setData, () => setFailed(true));
    }, [id]);
    useEffect(() => {
        // Opening a submitted proposal takes it into review.
        claimProposal(id).catch(() => {}).finally(load);
    }, [id, load]);

    const accept = async () => {
        if (!data) return;
        const ok = await showConfirm(withRoles(t, 'apprAcceptMessage', { kb: data.proposal.kbName }), t('apprAcceptTitle'), { confirmLabel: t('apprAccept') });
        if (!ok) return;
        setBusy(true);
        try {
            await acceptProposal(id);
            toast.success(fill(t('apprAccepted'), { kb: data.proposal.kbName }));
            onBack();
        } catch {
            toast.error(t('apprActionFailed'));
            setBusy(false);
            load();
        }
    };
    const remind = async (reviewId: string) => {
        try {
            await remindReviewer(id, reviewId);
            toast.success(t('apprReminded'));
        } catch {
            toast.error(t('apprActionFailed'));
        }
    };

    const p = data?.proposal;
    const c = data?.checkup;
    const open = p ? isOpenStatus(p.status) : false;
    // The category the topic gets on accept: the proposed one, else its current one.
    // (Accepting links an existing category case-insensitively, so a same-name one keeps its spelling.)
    const currentCategory = c?.content.categories[0];
    const categoryChanges = !!p?.category && p.category.toLowerCase() !== (currentCategory ?? '').toLowerCase();
    const shownCategory = categoryChanges ? p?.category : currentCategory ?? p?.category;

    return (
        <div className="@container flex flex-col gap-5">
            <SubViewHeader
                title={p ? (
                    <span className="flex flex-wrap items-center gap-2">
                        {p.kbName}
                        <Badge tone={statusTone(p.status)}>{statusLabel(p.status, t)}</Badge>
                    </span>
                ) : t('apprDetail')}
                back={{ trail: [t('apprTitle'), p?.kbName ?? t('apprDetail')], onClick: onBack }}
            />
            {failed && (
                <Alert tone="warning" icon={<Info />}>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('apprLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={load}>{t('asstRetry')}</Button>
                    </span>
                </Alert>
            )}
            {!data && !failed && <ItemGroup variant="card" aria-busy="true"><ItemSkeleton lines={2} /><ItemSkeleton lines={2} /><ItemSkeleton lines={2} /></ItemGroup>}
            {p && c && (
                <div className="grid grid-cols-1 gap-5 @3xl:grid-cols-[1.6fr_1fr]">
                    <div className="flex min-w-0 flex-col gap-5">
                        <section className="flex flex-col gap-2" aria-labelledby="appr-criteria">
                            <h3 id="appr-criteria" className="m-0 flex items-center gap-2 text-base font-semibold text-on-surface">
                                {t('apprCriteriaTitle')}
                                <Badge tone={c.ready ? 'success' : 'warning'}>{`${c.met} / ${c.total}`}</Badge>
                            </h3>
                            <ItemGroup variant="card">
                                {c.rules.map((r) => (
                                    <Item key={r.id} size="sm">
                                        <ItemMedia><RuleMark met={r.met} t={t} /></ItemMedia>
                                        <ItemContent>
                                            <ItemTitle>{ruleLabel(r, t, language)}</ItemTitle>
                                            <ItemDescription>{ruleDetail(r, t, language, { unrated: c.signals.unrated, open: c.open })}</ItemDescription>
                                        </ItemContent>
                                        {r.id === 'average' && r.value !== undefined && (
                                            <ItemActions><Stars value={r.value} /></ItemActions>
                                        )}
                                    </Item>
                                ))}
                            </ItemGroup>
                        </section>

                        <section className="flex flex-col gap-2" aria-labelledby="appr-usage">
                            <h3 id="appr-usage" className="m-0 flex flex-wrap items-baseline gap-x-2 text-base font-semibold text-on-surface">
                                {t('apprUsage')}
                                <span className="text-sm font-normal text-on-surface-variant">{withRoles(t, 'apprUsageHint')}</span>
                            </h3>
                            <Card className="grid grid-cols-2 gap-3 p-4 @xl:grid-cols-4">
                                <Stat value={String(c.signals.activeUsers)} label={t('apprActivePeople')} />
                                <Stat value={String(c.signals.chats)} label={t('apprChats')} />
                                <Stat value={`${c.answers.positive} / ${c.answers.negative}`} label={t('apprAnswersPosNeg')} />
                                <Stat value={c.rating.count > 0 ? formatAverage(c.rating.average, language) : '–'} label={fill(t('apprRatingOf'), { n: c.rating.count })} />
                            </Card>
                        </section>

                        {p.note && (
                            <section className="flex flex-col gap-2">
                                <h3 className="m-0 text-base font-semibold text-on-surface">{fill(t('apprNoteFrom'), { name: p.proposedBy?.name ?? '' })}</h3>
                                <blockquote className="m-0 rounded-lg bg-surface-container-low px-4 py-3 text-sm text-on-surface">{p.note}</blockquote>
                            </section>
                        )}
                        {categoryChanges && open && (
                            <Alert tone="info" icon={<Info />}>
                                {fill(t(p.newCategory ? 'apprNewCategory' : 'apprChangedCategory'), { name: p.category ?? '' })}
                            </Alert>
                        )}
                        {p.declineReason && (
                            <Alert tone="error" icon={<Info />}>{fill(t('apprDeclinedWith'), { reason: p.declineReason })}</Alert>
                        )}

                        <section className="flex flex-col gap-2" aria-labelledby="appr-reviews">
                            <h3 id="appr-reviews" className="m-0 flex flex-wrap items-baseline gap-x-2 text-base font-semibold text-on-surface">
                                {t('apprReviewsTitle')}
                                {p.reviewDueAt && <span className="text-sm font-normal text-on-surface-variant">{fill(t('apprDue'), { date: formatDate(p.reviewDueAt, language) })}</span>}
                            </h3>
                            {(p.reviews ?? []).length === 0 ? (
                                <p className="m-0 text-sm text-on-surface-variant">{t('apprNoReviews')}</p>
                            ) : (
                                <ItemGroup variant="card">
                                    {(p.reviews ?? []).map((r) => (
                                        <Item key={r.id} size="sm">
                                            <ItemMedia><Avatar initials={initialsOf(r.reviewer.name)} size="sm" /></ItemMedia>
                                            <ItemContent>
                                                <ItemTitle>{r.reviewer.name}</ItemTitle>
                                                <ItemDescription>
                                                    {r.submittedAt
                                                        ? `${formatDate(r.submittedAt, language)}${r.comment ? ` · „${r.comment}“` : ''}`
                                                        : r.endedAt ? t('apprReviewEnded') : fill(t('apprReviewPending'), { date: formatDate(r.dueAt, language) })}
                                                </ItemDescription>
                                            </ItemContent>
                                            <ItemActions>
                                                {r.recommendation ? (
                                                    <Badge tone={r.recommendation === 'recommend' ? 'success' : r.recommendation === 'not_recommend' ? 'error' : 'warning'}>
                                                        {t(`revOpt_${r.recommendation}`)}
                                                    </Badge>
                                                ) : !r.endedAt && open ? (
                                                    <Button variant="link" size="sm" className="px-0" onClick={() => void remind(r.id)}>{t('apprRemind')}</Button>
                                                ) : null}
                                            </ItemActions>
                                        </Item>
                                    ))}
                                </ItemGroup>
                            )}
                        </section>
                    </div>

                    <aside className="flex min-w-0 flex-col gap-4">
                        <section className="flex flex-col gap-2" aria-labelledby="appr-preview">
                            <h3 id="appr-preview" className="m-0 text-base font-semibold text-on-surface">{t('apprPreview')}</h3>
                            <Card className="flex flex-col gap-2 p-4">
                                <span className="text-base font-semibold text-on-surface">{c.content.name}</span>
                                {shownCategory ? <Badge tone="neutral" className="self-start">{shownCategory}</Badge> : null}
                                <p className="m-0 line-clamp-4 text-sm text-on-surface-variant">{c.content.description || c.content.headerText || t('apprNoDescription')}</p>
                                <span className="text-label-sm text-on-surface-variant">
                                    {[
                                        fill(t(c.content.fileCount === 1 ? 'pubRuleDocumentsOneShort' : 'pubRuleDocumentsManyShort'), { n: c.content.fileCount }),
                                        c.content.lastIngestedAt ? fill(t('apprAsOf'), { date: formatDate(c.content.lastIngestedAt, language) }) : null,
                                    ].filter(Boolean).join(' · ')}
                                </span>
                            </Card>
                        </section>
                        <Card className="flex flex-col divide-y divide-outline-variant px-4 py-1 text-sm">
                            <Meta label={t('apprProposedBy')} value={p.proposedBy?.name ?? '–'} />
                            <Meta label={t('apprSubmitted')} value={formatDate(p.createdAt, language)} />
                            {p.assignedAdmin && <Meta label={t('apprAssigned')} value={p.assignedAdmin.name} />}
                            {p.decidedBy && <Meta label={t('apprDecidedBy')} value={`${p.decidedBy.name}, ${formatDate(p.decidedAt, language)}`} />}
                            <Meta label={t('members')} value={String(c.signals.members)} />
                        </Card>
                    </aside>
                </div>
            )}

            <FooterActions slot={footerSlot}>
                {open && <span className="mr-auto hidden self-center text-sm text-on-surface-variant sm:inline">{t('apprAcceptHint')}</span>}
                {!open && <Button variant="outline" onClick={onBack}>{t('back')}</Button>}
                {open && (
                    <>
                        <Button variant="destructive-outline" onClick={() => setDeclining(true)} disabled={busy}>{t('apprDecline')}</Button>
                        <Button variant="outline" onClick={() => setRequesting(true)} disabled={busy}>
                            <UserPlus size={16} aria-hidden="true" />{t('apprRequestReview')}
                        </Button>
                        <Button onClick={() => void accept()} disabled={busy}>
                            {busy ? <Loader2 size={16} className="animate-spin" aria-hidden="true" /> : <Check size={16} aria-hidden="true" />}
                            {t('apprAccept')}
                        </Button>
                    </>
                )}
            </FooterActions>

            {declining && p && <DeclineDialog id={id} kbName={p.kbName} onClose={() => setDeclining(false)} onDone={() => { setDeclining(false); onBack(); }} />}
            {requesting && p && c && (
                <RequestReviewDialog
                    id={id}
                    kbName={p.kbName}
                    defaultDays={c.thresholds.reviewDays}
                    asked={(p.reviews ?? []).map((r) => r.reviewer.id)}
                    onClose={() => setRequesting(false)}
                    onDone={() => { setRequesting(false); load(); }}
                />
            )}
        </div>
    );
}

/** One or two initials of a name. */
const initialsOf = (name: string) => name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]!.toUpperCase()).join('') || '?';

function Stat({ value, label }: { value: string; label: string }) {
    return (
        <div className="flex flex-col gap-0.5">
            <span className="text-stat-lg tabular-nums text-on-surface">{value}</span>
            <span className="text-label-sm text-on-surface-variant">{label}</span>
        </div>
    );
}

function Meta({ label, value }: { label: string; value: string }) {
    return (
        <div className="flex items-center justify-between gap-3 py-2.5">
            <span className="text-on-surface-variant">{label}</span>
            <span className="text-right text-on-surface">{value}</span>
        </div>
    );
}

const DECLINE_SNIPPETS = ['apprSnippetDescription', 'apprSnippetSources', 'apprSnippetDuplicate', 'apprSnippetAudience'];

function DeclineDialog({ id, kbName, onClose, onDone }: { id: string; kbName: string; onClose: () => void; onDone: () => void }) {
    const { t } = useTheme();
    const toast = useToast();
    const [reason, setReason] = useState('');
    const [busy, setBusy] = useState(false);
    const submit = async () => {
        setBusy(true);
        try {
            await declineProposal(id, reason.trim());
            toast.success(fill(t('apprDeclined'), { kb: kbName }));
            onDone();
        } catch {
            toast.error(t('apprActionFailed'));
            setBusy(false);
        }
    };
    return (
        <Dialog open onOpenChange={(o) => { if (!o && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')}>
                <DialogHeader>
                    <DialogTitle>{fill(t('apprDeclineTitle'), { kb: kbName })}</DialogTitle>
                    <DialogDescription>{withRoles(t, 'apprDeclineDescription')}</DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-3">
                    <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('apprSnippets')}>
                        {DECLINE_SNIPPETS.map((k) => (
                            <Button key={k} type="button" variant="outline" size="sm"
                                onClick={() => setReason((r) => (r.trim() ? `${r.trim()} ${t(k)}` : t(k)))}>
                                {t(`${k}Label`)}
                            </Button>
                        ))}
                    </div>
                    <Textarea aria-label={t('apprDeclineReason')} rows={4} maxLength={2000} value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('apprDeclinePlaceholder')} />
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('cancel')}</Button>
                    <Button variant="destructive" onClick={() => void submit()} disabled={busy || !reason.trim()}>
                        {busy ? <Loader2 size={16} className="animate-spin" aria-hidden="true" /> : <X size={16} aria-hidden="true" />}{t('apprDecline')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

interface AdminUserRow { id: string; username: string; firstName?: string; lastName?: string; disabledAt?: string | null }
const displayName = (u: AdminUserRow) => [u.firstName, u.lastName].filter(Boolean).join(' ') || u.username;
const DUE_OPTIONS = [7, 14, 21, 30];

function RequestReviewDialog({ id, kbName, defaultDays, asked, onClose, onDone }: {
    id: string; kbName: string; defaultDays: number; asked: string[]; onClose: () => void; onDone: () => void;
}) {
    const { t, language } = useTheme();
    const toast = useToast();
    const [users, setUsers] = useState<AdminUserRow[]>([]);
    const [picked, setPicked] = useState<AdminUserRow[]>([]);
    const [query, setQuery] = useState('');
    const [days, setDays] = useState(defaultDays);
    const [note, setNote] = useState('');
    const [busy, setBusy] = useState(false);

    useEffect(() => {
        axios.get<AdminUserRow[]>(`${API_BASE_URL}/api/admin/users`).then((r) => setUsers(r.data), () => setUsers([]));
    }, []);
    const suggestions = useMemo(() => {
        const q = query.trim().toLowerCase();
        const taken = new Set([...asked, ...picked.map((p) => p.id)]);
        return users
            .filter((u) => !taken.has(u.id) && !u.disabledAt)
            .filter((u) => !q || displayName(u).toLowerCase().includes(q) || u.username.toLowerCase().includes(q))
            .slice(0, 8);
    }, [users, query, asked, picked]);
    const [openedAt] = useState(() => Date.now());
    const due = new Date(openedAt + days * 24 * 60 * 60 * 1000).toISOString();

    const submit = async () => {
        setBusy(true);
        try {
            const r = await requestReviews(id, picked.map((p) => p.id), days, note.trim());
            const skipped = picked.filter((u) => r.alreadyAsked?.includes(u.id)).map(displayName);
            const asked = fill(t(r.requested === 1 ? 'apprRequestedOne' : 'apprRequestedMany'), { n: r.requested });
            toast.success(skipped.length > 0 ? `${asked}. ${fill(t('apprAlreadyAsked'), { names: skipped.join(', ') })}` : asked);
            onDone();
        } catch {
            toast.error(t('apprActionFailed'));
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(o) => { if (!o && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')}>
                <DialogHeader>
                    <DialogTitle>{t('apprRequestTitle')}</DialogTitle>
                    <DialogDescription>{fill(t('apprRequestDescription'), { kb: kbName })}</DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-4">
                    <div className="flex flex-col gap-1.5">
                        <span className="text-sm font-semibold text-on-surface">{t('apprReviewers')}</span>
                        <TokenInput
                            aria-label={t('apprReviewers')}
                            chipsLabel={t('apprReviewersPicked')}
                            placeholder={t('apprReviewersPlaceholder')}
                            shouldFilter={false}
                            value={query}
                            onValueChange={setQuery}
                            onRemoveLast={() => setPicked((p) => p.slice(0, -1))}
                            suggestions={(
                                <>
                                    <ComboboxList>
                                        {suggestions.map((u) => (
                                            <ComboboxItem key={u.id} value={u.id} onSelect={() => { setPicked((p) => (p.length < 10 ? [...p, u] : p)); setQuery(''); }}>
                                                {displayName(u)} <span className="text-on-surface-variant">{u.username}</span>
                                            </ComboboxItem>
                                        ))}
                                    </ComboboxList>
                                    <ComboboxEmpty>{t('apprNoUsers')}</ComboboxEmpty>
                                </>
                            )}
                        >
                            {picked.map((u) => (
                                <TokenInputChip key={u.id} label={displayName(u)} onRemove={() => setPicked((p) => p.filter((x) => x.id !== u.id))} />
                            ))}
                        </TokenInput>
                    </div>
                    <div className="flex flex-col gap-1.5">
                        <span id="appr-due" className="text-sm font-semibold text-on-surface">{t('apprDeadline')}</span>
                        <div className="flex flex-wrap items-center gap-3">
                            <SegmentedControl
                                aria-labelledby="appr-due"
                                value={String(days)}
                                onValueChange={(v) => setDays(Number(v))}
                                options={[...new Set([defaultDays, ...DUE_OPTIONS])].sort((a, b) => a - b).map((d) => ({ value: String(d), label: fill(t('apprDays'), { n: d }) }))}
                            />
                            <span className="text-sm text-on-surface-variant">{fill(t('apprUntil'), { date: formatDate(due, language) })}</span>
                        </div>
                    </div>
                    <div className="flex flex-col gap-1.5">
                        <label htmlFor="appr-note" className="text-sm font-semibold text-on-surface">
                            {t('apprReviewNote')} <span className="font-normal text-on-surface-variant">{t('optional')}</span>
                        </label>
                        <Textarea id="appr-note" rows={2} maxLength={1000} value={note} onChange={(e) => setNote(e.target.value)} placeholder={t('apprReviewNotePlaceholder')} />
                    </div>
                    <p className="m-0 flex items-start gap-2 text-sm text-on-surface-variant">
                        <Info className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{t('apprAccessInfo')}
                    </p>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('cancel')}</Button>
                    <Button onClick={() => void submit()} disabled={busy || picked.length === 0}>
                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}
                        {fill(t(picked.length === 1 ? 'apprRequestSubmitOne' : 'apprRequestSubmitMany'), { n: picked.length })}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
