import { useEffect, useRef, useState } from 'react';
import { Copy, Pencil, GitBranch, RefreshCw, ThumbsUp, ThumbsDown, ExternalLink, Network } from 'lucide-react';
import { Button, Checkbox, MessageAction, MessageActions as DsMessageActions, Textarea, filterChipVariants } from '@ki4jlu/design-system';
import { FEEDBACK_REASONS, TECHNICAL_KINDS, type FeedbackDetails, type FeedbackReason, type Message, type TechnicalKind } from '../../types';
import { HAPTIC_PATTERNS, triggerHaptic } from '../../utils/haptics';
import { openExternal } from '../../utils/openExternal';
import { useTheme } from '../../contexts/ThemeContext';
import { useMessageActionRules, useMessageExport } from '../../hooks/useMessageActions';
import { AnswerExportMenu } from './AnswerExportMenu';
import { AnchoredPopover } from '../ui/AnchoredPopover';

interface MessageActionsProps {
    message: Message;
    onEdit?: () => void;
    onFork?: () => void;
    onRegenerate?: () => void;
    onFeedback?: (feedback: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => void;
    onViewGraph?: () => void;
    /** Offers copying the message text (the question row). */
    canCopy?: boolean;
    kbId?: string;
    questionText?: string;
    contentRef?: React.RefObject<HTMLDivElement | null>;
    /** Reports whether a popover opened from this row (feedback comment, export menu) is open. */
    onPopoverOpenChange?: (open: boolean) => void;
    /**
     * The turn is still running (the checks after the answer): the actions
     * that start a new turn — regenerate, branch — are disabled until it ends.
     */
    turnRunning?: boolean;
    negativeFeedbackRef?: React.RefObject<HTMLButtonElement | null>;
}

const MAX_COMMENT_LEN = 2000;

interface FeedbackThumbsProps {
    message: Message;
    onFeedback: (feedback: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => void;
    onOpenChange: (open: boolean) => void;
    t: (key: string) => string;
    negativeFeedbackRef?: React.RefObject<HTMLButtonElement | null>;
}

function FeedbackThumbs({ message, onFeedback, onOpenChange, t, negativeFeedbackRef }: FeedbackThumbsProps) {
    const [pendingRating, setPendingRating] = useState<'positive' | 'negative' | null>(null);
    const [comment, setComment] = useState('');
    const [reason, setReason] = useState<FeedbackReason | null>(null);
    const [copyChat, setCopyChat] = useState(true);
    const [named, setNamed] = useState(false);
    const [technicalKind, setTechnicalKind] = useState<TechnicalKind>('other');
    const technical = reason === 'technical';
    const positiveRef = useRef<HTMLButtonElement>(null);
    const fallbackNegativeRef = useRef<HTMLButtonElement>(null);
    const negativeRef = negativeFeedbackRef ?? fallbackNegativeRef;
    // Anchor the comment popover to whichever thumb opened it (§6: open from the thumb).
    const activeTriggerRef = pendingRating === 'negative' ? negativeRef : positiveRef;
    const open = pendingRating !== null;

    useEffect(() => { onOpenChange(open); }, [open, onOpenChange]);

    // Focus goes back to the thumb: the box's own controls are about to unmount.
    const closePopover = () => {
        activeTriggerRef.current?.focus();
        setPendingRating(null);
        setComment('');
        setReason(null);
        setCopyChat(true);
        setNamed(false);
        setTechnicalKind('other');
    };

    const submitWithComment = () => {
        if (pendingRating === null) return;
        const trimmed = comment.trim();
        const text = trimmed || undefined;
        if (pendingRating === 'negative') {
            const details: FeedbackDetails = {
                ...(reason ? { reason } : {}),
                ...(technical ? { technicalKind } : {}),
                copyChat: technical || copyChat,
                named,
            };
            onFeedback(pendingRating, text, details);
        } else if (text) {
            onFeedback(pendingRating, text);
        }
        closePopover();
    };

    const handleThumbClick = (rating: 'positive' | 'negative') => {
        // Toggle off if same rating already active.
        if (message.feedback === rating) {
            onFeedback(null);
            setPendingRating(null);
            setComment('');
            return;
        }
        // The negative rating waits for the reason and consent choices.
        triggerHaptic(HAPTIC_PATTERNS.action);
        if (rating === 'positive') onFeedback(rating);
        setPendingRating(rating);
        setComment('');
        setReason(null);
        setCopyChat(true);
        setNamed(false);
        setTechnicalKind('other');
    };

    return (
        <>
            <MessageAction
                ref={positiveRef}
                tooltip={t('helpfulAnswer')}
                aria-pressed={message.feedback === 'positive'}
                onClick={() => handleThumbClick('positive')}
            >
                <ThumbsUp className="size-4" aria-hidden="true" />
            </MessageAction>
            <MessageAction
                ref={negativeRef}
                tooltip={t('unhelpfulAnswer')}
                aria-pressed={message.feedback === 'negative'}
                onClick={() => handleThumbClick('negative')}
            >
                <ThumbsDown className="size-4" aria-hidden="true" />
            </MessageAction>

            <AnchoredPopover
                open={open}
                triggerRef={activeTriggerRef}
                onClose={closePopover}
                align="start"
                width={pendingRating === 'negative' ? 360 : 300}
                role="dialog"
                ariaLabel={pendingRating === 'negative' ? t('feedbackTitleNegative') : t('feedbackTitlePositive')}
            >
                <div className="flex flex-col gap-2 p-3">
                    <p className="m-0 text-sm font-semibold text-on-surface">
                        {pendingRating === 'negative' ? t('feedbackTitleNegative') : t('feedbackTitlePositive')}
                    </p>
                    {pendingRating === 'negative' && (
                        <>
                        <div role="group" aria-label={t('feedbackReasonGroup')} className="flex flex-wrap gap-1.5">
                            {FEEDBACK_REASONS.map((r) => (
                                // eslint-disable-next-line design-system/no-raw-ui-elements -- optional pick: FilterChips always has one chip on
                                <button
                                    key={r}
                                    type="button"
                                    aria-pressed={reason === r}
                                    className={filterChipVariants({ active: reason === r })}
                                    onClick={() => setReason(reason === r ? null : r)}
                                >
                                    {t(`feedbackReason_${r}`)}
                                </button>
                            ))}
                        </div>
                        <p className="m-0 text-xs text-on-surface-variant">{t('feedbackTechnicalHint')}</p>
                        {technical && (
                            <div role="group" aria-label={t('techKind')} className="flex flex-wrap gap-1.5">
                                {TECHNICAL_KINDS.map((kind) => (
                                    // eslint-disable-next-line design-system/no-raw-ui-elements -- shares the reason-chip pattern
                                    <button key={kind} type="button" aria-pressed={technicalKind === kind}
                                        className={filterChipVariants({ active: technicalKind === kind })}
                                        onClick={() => setTechnicalKind(kind)}>{t(`techKind_${kind}`)}</button>
                                ))}
                            </div>
                        )}
                        </>
                    )}
                    {/* eslint-disable-next-line jsx-a11y/no-autofocus */}
                    <Textarea autoFocus
                        value={comment}
                        onChange={(e) => setComment(e.target.value.slice(0, MAX_COMMENT_LEN))}
                        placeholder={t('feedbackCommentPlaceholder')}
                        rows={3}
                    />
                    {pendingRating === 'negative' && (
                        <>
                            <label className="flex items-start gap-2 text-sm text-on-surface">
                                <Checkbox checked={technical || copyChat} disabled={technical} onCheckedChange={(v) => setCopyChat(v === true)} className="mt-0.5" />
                                <span className="flex flex-col gap-0.5">
                                    {t('feedbackShareLabel')}
                                    <span className="text-xs text-on-surface-variant">{t(technical ? 'feedbackTechCopyHint' : 'feedbackShareHint')}</span>
                                </span>
                            </label>
                            <label className="flex items-start gap-2 text-sm text-on-surface">
                                <Checkbox checked={named} onCheckedChange={(v) => setNamed(v === true)} className="mt-0.5" />
                                <span className="flex flex-col gap-0.5">
                                    {t('feedbackNameLabel')}
                                    <span className="text-xs text-on-surface-variant">{t(technical ? 'feedbackTechNameHint' : 'feedbackNameHint')}</span>
                                </span>
                            </label>
                        </>
                    )}
                    <div className="flex items-center justify-between gap-2">
                        <span className="text-xs text-on-surface-variant">
                            {comment.length} / {MAX_COMMENT_LEN}
                        </span>
                        <div className="flex gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={closePopover}>
                                {t('cancel')}
                            </Button>
                            <Button type="button" size="sm" onClick={submitWithComment}>
                                {t('feedbackCommentSubmit')}
                            </Button>
                        </div>
                    </div>
                </div>
            </AnchoredPopover>
        </>
    );
}

export function MessageActions({ message, onEdit, onFork, onRegenerate, onFeedback, onViewGraph, canCopy, kbId, questionText, contentRef, onPopoverOpenChange, turnRunning = false, negativeFeedbackRef }: MessageActionsProps) {
    const { t } = useTheme();
    const rules = useMessageActionRules(message, { onEdit, onFork, onRegenerate, onFeedback, onViewGraph, contentRef });
    const exporter = useMessageExport(message);
    const [feedbackOpen, setFeedbackOpen] = useState(false);
    const [exportOpen, setExportOpen] = useState(false);
    const popoverOpen = feedbackOpen || exportOpen;

    useEffect(() => {
        onPopoverOpenChange?.(popoverOpen);
        return () => { if (popoverOpen) onPopoverOpenChange?.(false); };
    }, [popoverOpen, onPopoverOpenChange]);

    const act = (fn: () => void) => () => { triggerHaptic(HAPTIC_PATTERNS.action); fn(); };

    const traceUrl = rules.traceUrl;

    return (
        <DsMessageActions className={message.role === 'user' ? 'flex-wrap justify-end' : 'flex-wrap'}>
            {canCopy && (
                <MessageAction tooltip={t('copy')} onClick={act(exporter.copy)}>
                    <Copy className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
            {rules.edit && onEdit && (
                <MessageAction tooltip={t('editMessage')} onClick={act(onEdit)}>
                    <Pencil className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
            {rules.feedback && onFeedback && (
                <FeedbackThumbs negativeFeedbackRef={negativeFeedbackRef} message={message} onFeedback={onFeedback} onOpenChange={setFeedbackOpen} t={t} />
            )}
            {rules.regenerate && onRegenerate && (
                <MessageAction tooltip={t('regenerateResponse')} onClick={act(onRegenerate)} disabled={turnRunning}>
                    <RefreshCw className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
            {rules.fork && onFork && (
                <MessageAction tooltip={t('forkFromHere')} onClick={act(onFork)} disabled={turnRunning}>
                    <GitBranch className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
            {rules.export && contentRef && (
                <AnswerExportMenu
                    message={message}
                    kbId={kbId}
                    questionText={questionText}
                    contentRef={contentRef}
                    onOpenChange={setExportOpen}
                    t={t}
                />
            )}
            {rules.graph && onViewGraph && (
                <MessageAction tooltip={t('viewGraphForAnswer')} onClick={act(onViewGraph)}>
                    <Network className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
            {traceUrl && (
                <MessageAction tooltip={t('viewTrace')} onClick={act(() => openExternal(traceUrl))}>
                    <ExternalLink className="size-4" aria-hidden="true" />
                </MessageAction>
            )}
        </DsMessageActions>
    );
}
