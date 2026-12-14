import { useCallback, useEffect, useState } from 'react';
import axios from 'axios';
import { CircleCheck, Clock, Globe, Info, Loader2, Lock, Send, Undo2, Users } from 'lucide-react';
import {
    Badge, Button, Combobox, ComboboxContent, ComboboxEmpty, ComboboxInput, ComboboxItem, ComboboxList, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemSkeleton, ItemTitle,
    Alert, Textarea,
} from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../../api';
import { useTheme } from '../../../contexts/ThemeContext';
import { useModalContext } from '../../../contexts/ModalContext';
import { useToast } from '../../../contexts/ToastContext';
import { FooterActions } from '../../admin/FooterActions';
import type { KbSettingsSection } from '../../../types';
import {
    fetchPublication, isOpenStatus, proposePublication, remindRaters, withdrawProposal,
    type CheckupRule, type Proposal, type PublicationView, type TopicFreshness,
} from '../../../publication/api';
import { UpdateInterval } from './UpdateInterval';
import { useTopicFreshness } from './topicFreshness';
import { RuleMark, Stars } from '../../publication/parts';
import { errorInfo, userErrorMessage } from '../../../utils/userErrors';
import { fill, formatAverage, formatDate, ruleDetail, ruleLabel, statusLabel, statusTone, withRoles } from '../../../publication/format';

interface Props {
    kbId: string;
    footerSlot: HTMLElement | null;
    onOpenSection: (s: KbSettingsSection) => void;
    onClose: () => void;
}

const MAX_NOTE = 2000;

/**
 * Thema-Einstellungen › Veröffentlichung: the readiness checkup of a private
 * topic (its content, and how its group tested and rated it), the proposal to
 * publish it for everyone and the proposal's state. One rule set with the
 * admins' queue — the server computes it (GET /api/kb/{id}/publication).
 */
export function PublicationSection({ kbId, footerSlot, onOpenSection, onClose }: Props) {
    const { t, language } = useTheme();
    const toast = useToast();
    const { showConfirm } = useModalContext();
    const [view, setView] = useState<PublicationView | null>(null);
    const freshness = useTopicFreshness(kbId);
    const [failed, setFailed] = useState(false);
    const [note, setNote] = useState('');
    const [category, setCategory] = useState('');
    const [categories, setCategories] = useState<string[]>([]);
    const [busy, setBusy] = useState(false);

    const load = useCallback(() => {
        setFailed(false);
        fetchPublication(kbId).then((v) => {
            setView(v);
            setCategory((c) => c || v.proposal?.category || v.checkup.content.categories[0] || '');
        }, () => setFailed(true));
    }, [kbId]);
    useEffect(load, [load]);
    useEffect(() => {
        axios.get<{ name: string }[]>(`${API_BASE_URL}/api/kb-categories`).then(
            (r) => setCategories(r.data.map((c) => c.name)),
            () => setCategories([]),
        );
    }, []);

    if (failed) {
        return (
            <div className="pt-6">
                <Alert tone="warning" icon={<Info />}>
                    <span className="flex flex-wrap items-center gap-x-3">
                        {t('pubLoadFailed')}
                        <Button variant="link" size="sm" className="px-0" onClick={load}>{t('asstRetry')}</Button>
                    </span>
                </Alert>
            </div>
        );
    }
    if (!view) {
        return (
            <div className="flex flex-col gap-4 pt-6" aria-busy="true" aria-label={t('loading')}>
                <ItemGroup variant="card"><ItemSkeleton media lines={2} /></ItemGroup>
                <ItemGroup variant="card">{[0, 1, 2, 3].map((i) => <ItemSkeleton key={i} media lines={2} />)}</ItemGroup>
            </div>
        );
    }

    const { checkup, proposal } = view;
    const open = proposal && isOpenStatus(proposal.status);
    // New = in neither the catalog nor the topic's own categories (the admins create it on accept).
    const typedNew = category.trim() !== '' && ![...categories, ...checkup.content.categories].some((c) => c.toLowerCase() === category.trim().toLowerCase());
    // A category other than the topic's current one goes with the proposal; accepting links it.
    const proposedCategory = category.trim() !== '' && category.trim().toLowerCase() !== (checkup.content.categories[0] ?? '').toLowerCase() ? category.trim() : '';
    // A category the owner types counts: the admins check new ones with the proposal.
    const rules = checkup.rules.map((r) => (r.id === 'category' && !r.met && category.trim() ? { ...r, met: true, detail: category.trim() } : r));
    const met = rules.filter((r) => r.met).length;
    const ready = met === rules.length;
    const missing = rules.length - met;

    const propose = async () => {
        setBusy(true);
        try {
            await proposePublication(kbId, note.trim(), proposedCategory);
            toast.success(t('pubProposed'));
            setNote('');
            load();
        } catch (err) {
            // A mapped code names the cause; anything else keeps the section's own message.
            toast.error(errorInfo(err).code ? userErrorMessage(err, t, { fallbackKey: 'pubProposeFailed' }) : t('pubProposeFailed'));
            load();
        } finally {
            setBusy(false);
        }
    };
    const withdraw = async () => {
        if (!await showConfirm(t('pubWithdrawMessage'), t('pubWithdrawTitle'), { tone: 'destructive', confirmLabel: t('pubWithdraw') })) return;
        setBusy(true);
        try {
            await withdrawProposal(kbId);
            load();
        } catch {
            toast.error(t('pubWithdrawFailed'));
        } finally {
            setBusy(false);
        }
    };
    const remind = async () => {
        try {
            const r = await remindRaters(kbId);
            toast.success(fill(t(r.notified === 1 ? 'pubRemindedOne' : 'pubRemindedMany'), { n: r.notified }));
        } catch (err) {
            const next = axios.isAxiosError(err) ? (err.response?.data as { nextAt?: string } | undefined)?.nextAt : undefined;
            toast.error(next ? fill(t('pubRemindTooSoon'), { date: formatDate(next, language) }) : t('pubRemindFailed'));
        }
    };

    const fixAction = (rule: CheckupRule) => {
        if (rule.met && rule.id !== 'ratings') return null;
        switch (rule.id) {
            case 'name':
            case 'description':
                return <Button variant="link" size="sm" className="px-0" onClick={() => onOpenSection('start')}>{t('pubFixStartPage')}</Button>;
            case 'ratings':
                return checkup.signals.unrated > 0
                    ? <Button variant="link" size="sm" className="px-0" onClick={() => void remind()}>{t('pubRemindMembers')}</Button>
                    : <Button variant="link" size="sm" className="px-0" onClick={() => onOpenSection('members')}>{t('pubInviteMembers')}</Button>;
            case 'average':
            case 'open_feedback':
                // A private topic nobody else belongs to has no Feedback section yet.
                // Same rule as the dialog: members without expert reviewers (userCount).
                if (view.visibility !== 'public' && (freshness.data?.userCount ?? 2) < 2) {
                    return <Button variant="link" size="sm" className="px-0" onClick={() => onOpenSection('members')}>{t('pubInviteMembers')}</Button>;
                }
                return <Button variant="link" size="sm" className="px-0" onClick={() => onOpenSection('feedback')}>{t('pubFixFeedback')}</Button>;
            default:
                return null;
        }
    };

    const testingRow = (rule: CheckupRule) => (
        <Item key={rule.id} size="sm">
            <ItemMedia><RuleMark met={rule.met} t={t} /></ItemMedia>
            <ItemContent>
                <ItemTitle>{ruleLabel(rule, t, language)}</ItemTitle>
                <ItemDescription>{ruleDetail(rule, t, language, { unrated: checkup.signals.unrated, open: checkup.open })}</ItemDescription>
            </ItemContent>
            <ItemActions className="flex-wrap justify-end gap-x-3">
                {rule.id === 'ratings' && (
                    <span className="flex items-center gap-2 text-sm tabular-nums text-on-surface">
                        <span aria-hidden="true" className="h-1.5 w-24 overflow-hidden rounded-full bg-surface-container-high">
                            <span className="block h-full rounded-full bg-primary" style={{ width: `${Math.min(100, ((rule.value ?? 0) / Math.max(1, rule.threshold ?? 1)) * 100)}%` }} />
                        </span>
                        {`${rule.value ?? 0} / ${rule.threshold ?? 0}`}
                    </span>
                )}
                {rule.id === 'average' && rule.value !== undefined && (
                    <span className="flex items-center gap-1.5 text-sm font-semibold text-on-surface">
                        <Stars value={rule.value} />
                        {formatAverage(rule.value, language)}
                    </span>
                )}
                {rule.id === 'open_feedback' && checkup.open > 0 && (
                    <Badge tone={rule.met ? 'neutral' : 'error'}>{fill(t('pubOpenBadge'), { n: checkup.open })}</Badge>
                )}
                {fixAction(rule)}
            </ItemActions>
        </Item>
    );

    const contentRules = rules.filter((r) => r.group === 'content' && r.id !== 'category');
    const categoryRule = rules.find((r) => r.id === 'category');
    const testingRules = rules.filter((r) => r.group === 'testing');
    const isPublic = view.visibility === 'public';

    return (
        <div className="@container flex flex-col gap-6 pt-6">
            {!isPublic && !open && (
                <p className="m-0 max-w-prose text-sm text-on-surface-variant">{t('pubIntro')}</p>
            )}

            <StatusCard view={view} met={met} total={rules.length} ready={ready} freshness={freshness.data} />
            <UpdateInterval kbId={kbId} freshness={freshness} />

            {open && proposal && <ProposalProgress proposal={proposal} />}

            {!isPublic && !open && (
                <>
                    <section className="flex flex-col gap-2" aria-labelledby="pub-content">
                        <h3 id="pub-content" className="m-0 flex items-baseline gap-2 text-base font-semibold text-on-surface">
                            {t('pubGroupContent')}
                            <span className="text-sm font-normal text-on-surface-variant">
                                {fill(t('pubGroupMet'), { met: rules.filter((r) => r.group === 'content' && r.met).length, total: rules.filter((r) => r.group === 'content').length })}
                            </span>
                        </h3>
                        <ItemGroup variant="card">
                            {contentRules.map((rule) => (
                                <Item key={rule.id} size="sm">
                                    <ItemMedia><RuleMark met={rule.met} t={t} /></ItemMedia>
                                    <ItemContent>
                                        <ItemTitle>{ruleLabel(rule, t, language)}</ItemTitle>
                                        <ItemDescription>{ruleDetail(rule, t, language)}</ItemDescription>
                                    </ItemContent>
                                    <ItemActions>{fixAction(rule)}</ItemActions>
                                </Item>
                            ))}
                            {categoryRule && (
                                <Item size="sm">
                                    <ItemMedia><RuleMark met={categoryRule.met} t={t} /></ItemMedia>
                                    <ItemContent>
                                        <ItemTitle>{t('pubRule_category')}</ItemTitle>
                                        <ItemDescription>{t('pubCategoryHint')}</ItemDescription>
                                    </ItemContent>
                                    <ItemActions className="gap-2">
                                        {typedNew && <Badge tone="neutral">{t('pubCategoryNew')}</Badge>}
                                        <CategoryPicker value={category} options={categories} onChange={setCategory} />
                                    </ItemActions>
                                </Item>
                            )}
                        </ItemGroup>
                    </section>

                    <section className="flex flex-col gap-2" aria-labelledby="pub-testing">
                        <h3 id="pub-testing" className="m-0 flex flex-wrap items-baseline gap-x-2 text-base font-semibold text-on-surface">
                            {t('pubGroupTesting')}
                            <span className="text-sm font-normal text-on-surface-variant">{withRoles(t, 'pubGroupTestingHint')}</span>
                        </h3>
                        <ItemGroup variant="card">{testingRules.map(testingRow)}</ItemGroup>
                        <p className="m-0 flex items-center gap-2 text-sm text-on-surface-variant">
                            <Info className="size-3.5 shrink-0" aria-hidden="true" />
                            {fill(t('pubThresholdsNote'), { days: checkup.thresholds.ratingMaxAgeDays })}
                        </p>
                    </section>

                    {ready && (
                        <div className="flex flex-col gap-1.5">
                            <label htmlFor="pub-note" className="text-sm font-semibold text-on-surface">
                                {t('pubNoteLabel')} <span className="font-normal text-on-surface-variant">{t('optional')}</span>
                            </label>
                            <Textarea id="pub-note" rows={3} value={note} maxLength={MAX_NOTE} onChange={(e) => setNote(e.target.value)} />
                            <span className="text-sm text-on-surface-variant">{t('pubNoteHint')}</span>
                        </div>
                    )}
                    {ready && <Alert tone="info" icon={<Info />}>{withRoles(t, 'pubOwnershipNotice')}</Alert>}
                </>
            )}

            {proposal?.status === 'declined' && proposal.declineReason && !open && !isPublic && (
                <Alert tone="error" icon={<Info />}>
                    <span className="flex flex-col gap-1">
                        <strong>{fill(t('pubDeclinedOn'), { date: formatDate(proposal.decidedAt, language) })}</strong>
                        <span>{proposal.declineReason}</span>
                    </span>
                </Alert>
            )}

            {open && proposal?.note && (
                <section className="flex flex-col gap-2">
                    <h3 className="m-0 text-base font-semibold text-on-surface">{t('pubYourNote')}</h3>
                    <blockquote className="m-0 rounded-lg bg-surface-container-low px-4 py-3 text-sm text-on-surface">{proposal.note}</blockquote>
                </section>
            )}
            {open && <Alert tone="info" icon={<Info />}>{t('pubOpenEditHint')}</Alert>}

            <FooterActions slot={footerSlot}>
                <span className="mr-auto self-center text-sm text-on-surface-variant" role="status">
                    {isPublic ? t('pubFooterPublic') : open ? fill(t('pubFooterOpen'), { date: formatDate(proposal?.createdAt, language) })
                        : ready ? t('pubFooterReady') : fill(t(missing === 1 ? 'pubFooterMissingOne' : 'pubFooterMissingMany'), { n: missing })}
                </span>
                {open && (
                    <Button variant="outline" onClick={() => void withdraw()} disabled={busy}>
                        <Undo2 size={16} aria-hidden="true" />{t('pubWithdraw')}
                    </Button>
                )}
                <Button variant="outline" onClick={onClose}>{t('close')}</Button>
                {!isPublic && !open && (
                    <Button onClick={() => void propose()} disabled={!ready || busy}>
                        {busy ? <Loader2 size={16} className="animate-spin" aria-hidden="true" /> : <Send size={16} aria-hidden="true" />}
                        {proposal?.status === 'declined' ? t('pubProposeAgain') : t('pubPropose')}
                    </Button>
                )}
            </FooterActions>
        </div>
    );
}

/** The topic's category: one of the catalog's, or a new one typed in (the admins check it with the proposal). */
function CategoryPicker({ value, options, onChange }: { value: string; options: string[]; onChange: (v: string) => void }) {
    const { t } = useTheme();
    const [open, setOpen] = useState(false);
    return (
        <div className="w-56">
            <Combobox open={open} onOpenChange={setOpen}>
                <ComboboxInput
                    value={value}
                    maxLength={100}
                    onValueChange={onChange}
                    onFocus={() => setOpen(true)}
                    aria-label={t('pubCategoryInput')}
                    placeholder={t('pubCategoryPlaceholder')}
                />
                <ComboboxContent>
                    <ComboboxList>
                        {options.map((c) => (
                            <ComboboxItem key={c} value={c} onSelect={() => { onChange(c); setOpen(false); }}>{c}</ComboboxItem>
                        ))}
                    </ComboboxList>
                    <ComboboxEmpty>{value.trim() ? fill(t('pubCategoryNewHint'), { name: value.trim() }) : t('pubCategoryNone')}</ComboboxEmpty>
                </ComboboxContent>
            </Combobox>
        </div>
    );
}

function StatusCard({ view, met, total, ready, freshness }: { view: PublicationView; met: number; total: number; ready: boolean; freshness: TopicFreshness | null }) {
    const publishedAt = freshness?.publishedAt;
    const shared = !!freshness?.shared;
    const { t, language } = useTheme();
    const p = view.proposal;
    const open = p && isOpenStatus(p.status);
    let icon = shared ? <Users aria-hidden="true" /> : <Lock aria-hidden="true" />;
    let tone: 'neutral' | 'success' | 'primary' | 'tint' = 'neutral';
    let title = t(shared ? 'pubStateShared' : 'pubStatePrivate');
    let desc = p?.status === 'withdrawn' ? t('pubStateWithdrawn') : p?.status === 'declined' ? t('pubStateDeclined') : t('pubStateNotProposed');
    if (view.visibility === 'public' && !view.isPublished) {
        // Staged (a system admin's direct publish): public, not in „Entdecken" yet.
        icon = <Globe aria-hidden="true" />; tone = 'tint';
        title = t('pubStateStaged');
        desc = t('pubStateStagedDesc');
    } else if (view.visibility === 'public') {
        icon = <Globe aria-hidden="true" />; tone = 'success';
        title = t('pubStatePublic');
        // The last publication: an accepted proposal or a system admin's direct publish (freshness).
        const since = publishedAt ?? (p?.status === 'accepted' ? p.decidedAt : undefined);
        desc = since ? fill(t('pubStateAcceptedOn'), { date: formatDate(since, language) }) : t('pubStatePublicDesc');
    } else if (open) {
        icon = <Clock aria-hidden="true" />; tone = 'tint';
        title = t('pubStateInReview');
        desc = fill(t('pubStateProposedOn'), { date: formatDate(p.createdAt, language), name: p.proposedBy?.name ?? '' });
    } else if (ready) {
        icon = <CircleCheck aria-hidden="true" />; tone = 'success';
        title = t('pubStateReady');
        desc = t('pubStateReadyDesc');
    }
    return (
        <ItemGroup variant="card">
            <Item>
                <ItemMedia><IconTile tone={tone} size="md">{icon}</IconTile></ItemMedia>
                <ItemContent>
                    <ItemTitle>{title}</ItemTitle>
                    <ItemDescription>{desc}</ItemDescription>
                    {freshness && (shared || view.visibility === 'public') && (
                        <ItemDescription>{fill(t(freshness.userCount === 1 ? 'pubUsedByOne' : 'pubUsedBy'), { n: freshness.userCount })}</ItemDescription>
                    )}
                </ItemContent>
                <ItemActions>
                    {open && p ? <Badge tone={statusTone(p.status)}>{statusLabel(p.status, t)}</Badge>
                        : view.visibility === 'private' && <Badge tone={ready ? 'success' : 'warning'}>{fill(t('pubMetBadge'), { met, total })}</Badge>}
                </ItemActions>
            </Item>
        </ItemGroup>
    );
}

/** Eingereicht → In Prüfung → Fach-Review → Entscheidung. */
function ProposalProgress({ proposal }: { proposal: Proposal }) {
    const { t, language } = useTheme();
    const reviewing = proposal.status === 'review_requested' || proposal.reviewCount > 0;
    const steps = [
        { label: t('pubStepSubmitted'), sub: formatDate(proposal.createdAt, language), done: true, now: proposal.status === 'submitted' },
        { label: t('pubStepInReview'), sub: proposal.status === 'submitted' ? t('pubStepPending') : '', done: proposal.status !== 'submitted', now: proposal.status === 'in_review' && !reviewing },
        {
            label: t('pubStepExpert'),
            sub: proposal.status === 'review_requested' && proposal.reviewDueAt
                ? fill(t('pubStepExpertUntil'), { date: formatDate(proposal.reviewDueAt, language) })
                : reviewing ? fill(t('pubStepExpertDone'), { n: proposal.reviewsSubmitted, total: proposal.reviewCount }) : t('pubStepOptional'),
            done: reviewing && proposal.status !== 'review_requested',
            now: proposal.status === 'review_requested',
        },
        { label: t('pubStepDecision'), sub: t('pubStepPending'), done: false, now: false },
    ];
    return (
        <ol className="m-0 grid list-none grid-cols-2 gap-3 p-0 @lg:grid-cols-4" aria-label={t('pubProgress')}>
            {steps.map((s) => (
                <li key={s.label} className="flex flex-col gap-1.5" aria-current={s.now ? 'step' : undefined}>
                    <span aria-hidden="true" className={`h-1 rounded-full ${s.done ? 'bg-primary' : s.now ? 'bg-primary/50' : 'bg-outline-variant'}`} />
                    <span className={`text-sm font-semibold ${s.done || s.now ? 'text-on-surface' : 'text-on-surface-variant'}`}>{s.label}</span>
                    {s.sub && <span className="text-label-sm text-on-surface-variant">{s.sub}</span>}
                </li>
            ))}
        </ol>
    );
}
