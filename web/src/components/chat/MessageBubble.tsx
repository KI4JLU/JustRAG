import { turnNoticeKey } from '../../chatTurns/notice';
import { answerWorkState } from '../agentSteps/workState';
import { isQueuedAnswer } from './queuedAnswer';
import { memo, useState, useMemo, useEffect, useRef, useCallback } from 'react';
import { motion } from 'framer-motion';
import { FileText, ChevronDown, Check, AlertTriangle, Info, SquareSlash } from 'lucide-react';
import {
    Alert, AlertAction, AlertDescription, Badge, Button,
    HoverPreviewGroup, MessageToolbar, PromptInputChip, Sources, SourcesContent, SourcesTrigger,
} from '@ki4jlu/design-system';
import type { FeedbackDetails, Message, MessageAttachment, MessageVerification, MessageConflict } from '../../types';
import { flaggedClaimsFor } from '../../utils/verification';
import { useReducedMotion } from '../../hooks/useReducedMotion';
import { MessageActions } from './MessageActions';
import { MessageContextMenu } from './MessageContextMenu';
import { InlineMessageEditor } from './InlineMessageEditor';
import MessageContent from './MessageContent';
import { messageSectionKey, type MessageSection } from '../../hooks/useMessageSections';
import { useIsMobileContext } from '../../contexts/MobileContext';
import { useTheme } from '../../contexts/ThemeContext';
import { HAPTIC_PATTERNS, triggerHaptic } from '../../utils/haptics';
import { withoutCitations } from '../../utils/citations';
import { buildCitationModel, citationSpanMap, citingTextByRaw, type CitedSource } from '../../utils/sourceDisplay';
import { citationMarkers } from '../../utils/citationRefs';
import { isTempMessageId } from '../../utils/messageTree';
import { normalizeMathDelimiters } from '../../utils/markdownMath';
import { SourceList } from '../sources/SourceList';
import { useSourcePanel } from '../../contexts/SourcePanelContext';
import { formatMessageTime } from '../../utils/chatDates';
import { previewKindOf } from '../../utils/previewKind';
import { AgentFiles } from './AgentFiles';
import { AttachmentChipItem } from './AttachmentChipItem';
import { InjectionBadge } from '../files/InjectionBadge';
import { sentSkill } from '../../hooks/useAgentSkills';

interface MessageBubbleProps {
    /** The message belongs to an agent chat (MessageContent's agentChat). */
    agentChat?: boolean;
    blockRemoteMedia?: boolean;
    message: Message;
    readOnly?: boolean;
    isStreaming?: boolean;
    /** An agent answer paused for the user's decision: it is not finished, so it has no footer. */
    awaitingDecision?: boolean;
    /** The last message of the transcript: its action row stays visible at rest. */
    isLatest?: boolean;
    onPdfOpen?: (fileId: string, fileName: string, page: number) => void;
    onEdit?: (messageId: string, newContent: string) => void;
    onFork?: (messageId: string) => void;
    onRegenerate?: (messageId: string) => void;
    onRetrySend?: (messageId: string) => void;
    onFeedback?: (messageId: string, feedback: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => void;
    isEditing?: boolean;
    onEditCancel?: () => void;
    onPreviewSource?: (fileId: string, fileName: string) => void;
    /** Opens a chat attachment (the user's own file) in the preview window. */
    onPreviewAttachment?: (attachment: MessageAttachment) => void;
    onViewGraph?: (messageId: string) => void;
    /** The topic the Word export posts to; absent hides that export. */
    kbId?: string;
    questionText?: string;
    // Expand state for the height-changing answer sections. Owned by the chat
    // view rather than this component: the list is virtualized, so local state
    // here would reset on remount and change the item's measured height mid
    // scroll. See useMessageSections.
    reasoningOpen?: boolean;
    sourcesOpen?: boolean;
    confidenceOpen?: boolean;
    conflictsOpen?: boolean;
    onToggleSection?: (messageId: string, section: MessageSection) => void;
    /**
     * Whether the caller may see an answer's citations
     * (capabilities.seeCitations; default true, as from a backend without
     * capabilities). false renders the answer without them — no inline
     * markers or source popover, no source list, no conflict report — see
     * withoutCitations.
     */
    showCitations?: boolean;
    literalBrackets?: boolean;
    /** false leaves out the "no matching sources" note under an answer without
     * cited sources — an agent answer often needs none. */
    noSourcesNote?: boolean;
}

interface ConfidenceProps {
    verification: MessageVerification;
    t: (key: string) => string;
}

// confidenceTone maps a verification verdict to a status tone: success ≥80,
// warning ≥60, error below that and when unverified. Shared by the confidence
// chip and its expandable breakdown.
function confidenceTone(verification: MessageVerification): { tone: 'success' | 'warning' | 'error'; bar: string; labelKey: string } {
    const { verified, score } = verification;
    if (!verified) return { tone: 'error', bar: 'bg-error', labelKey: 'verificationUnverified' };
    if (score >= 80) return { tone: 'success', bar: 'bg-success', labelKey: 'verificationVerified' };
    if (score >= 60) return { tone: 'warning', bar: 'bg-warning', labelKey: 'verificationPartial' };
    return { tone: 'error', bar: 'bg-error', labelKey: 'verificationLowConfidence' };
}

// hasFactcheckOutput reports whether the LLM-based factchecker actually
// produced a verdict on this message. The MessageVerification blob is shared
// with the deterministic citation validator, which leaves score=0 / issues=[]
// untouched when the factchecker didn't run. Without this gate, an answer
// that only carries citation-validator output would render a spurious red
// "Unverified" badge driven by the falsy factchecker defaults.
function hasFactcheckOutput(v: MessageVerification): boolean {
    return v.score > 0 || (v.issues?.length ?? 0) > 0;
}

type SuspectReason = 'out_of_range' | 'no_overlap';

// suspectCitations maps the raw citation numbers the n-gram validator could
// not back up to the validator's reason: their chips are amber (colour only)
// and the preview says why. Undefined when validation didn't run or flagged
// nothing.
function suspectCitations(v: MessageVerification | null | undefined): Map<number, SuspectReason> | undefined {
    if (!v?.citations?.length) return undefined;
    const out = new Map<number, SuspectReason>();
    for (const c of v.citations) {
        if (!c.verified) out.set(c.n, c.reason);
    }
    return out.size > 0 ? out : undefined;
}

// The footer's toggles (confidence, conflicts) read like the „Quellen" trigger
// beside them: text with a chevron, no grey box on hover — the hover is a
// slight fade, the open state the rotated chevron.
const footerChipClass = 'group h-8 gap-1 px-1 py-0 hover:bg-transparent hover:opacity-80';

const chevronClass = 'size-3.5 transition-transform motion-reduce:transition-none group-aria-expanded:rotate-180';

// ConfidenceChip is the answer-footer chip ("✓ Geprüft · 92%"). Clicking it
// toggles the ConfidenceDetails breakdown (owned by MessageBubble).
function ConfidenceChip({ verification, t, open, onToggle }: ConfidenceProps & { open: boolean; onToggle: () => void }) {
    const { verified, score } = verification;
    const c = confidenceTone(verification);
    return (
        <Button type="button" variant="ghost" size="sm" className={footerChipClass} onClick={onToggle} aria-expanded={open}>
            <Badge appearance="text" tone={c.tone}>
                <Check className="size-3.5" aria-hidden="true" />
                {t(c.labelKey)}{verified ? ` · ${score}%` : ''}
            </Badge>
            <ChevronDown className={chevronClass} aria-hidden="true" />
        </Button>
    );
}

// ConfidenceDetails is the expandable fact-check breakdown: a score bar plus
// per-method counts (wortgenau / semantisch / Hinweise) derived from the
// citation validator + factuality verifier output.
function ConfidenceDetails({ verification, t }: ConfidenceProps) {
    const { score, issues, citations } = verification;
    const c = confidenceTone(verification);
    const exact = citations?.filter(x => x.verified && x.method !== 'semantic').length ?? 0;
    const semantic = citations?.filter(x => x.verified && x.method === 'semantic').length ?? 0;
    const hints = (issues?.length ?? 0) + (citations?.filter(x => !x.verified).length ?? 0);
    return (
        <div className="mt-2 flex max-w-[420px] flex-col gap-2 rounded-lg border border-outline-variant bg-surface-container-low p-3">
            <div className="h-1.5 overflow-hidden rounded-full bg-outline-variant">
                {/* The width is the score itself, so it stays a style value. */}
                <div
                    className={`h-full rounded-full transition-[width] duration-300 motion-reduce:transition-none ${c.bar}`}
                    style={{ width: `${Math.max(0, Math.min(100, score))}%` }}
                />
            </div>
            <div className="flex flex-wrap gap-4 text-xs text-on-surface-variant">
                <span><strong className="text-on-surface">{exact}</strong> {t('confidenceExactMatch')}</span>
                <span><strong className="text-on-surface">{semantic}</strong> {t('confidenceSemantic')}</span>
                <span><strong className="text-on-surface">{hints}</strong> {t('confidenceHints')}</span>
            </div>
            {issues && issues.length > 0 && (
                <ul className="m-0 list-disc pl-4 text-xs text-on-surface-variant">
                    {issues.map((iss, i) => <li key={i}>{iss}</li>)}
                </ul>
            )}
        </div>
    );
}

// ConflictsChip is the "Widersprüchliche Quellen" / "Conflicting sources"
// answer-footer chip (Wave 5 conflict surfacing), shown next to the
// confidence chip whenever the turn's report found at least one conflict
// among the cited sources. Click toggles ConflictsDetails — same
// caller-owned-open-state pattern as ConfidenceChip (see useMessageSections;
// the state has to live above the virtualized message list).
function ConflictsChip({ count, t, open, onToggle }: { count: number; t: (key: string) => string; open: boolean; onToggle: () => void }) {
    return (
        <Button
            type="button"
            variant="ghost"
            size="sm"
            className={footerChipClass}
            onClick={onToggle}
            aria-expanded={open}
            aria-label={t('conflictsBadge')}
        >
            <Badge appearance="text" tone="error">
                <AlertTriangle className="size-3.5" aria-hidden="true" />
                {t('conflictsBadge')} · {count}
            </Badge>
            <ChevronDown className={chevronClass} aria-hidden="true" />
        </Button>
    );
}

// CONFLICT_KIND_KEY maps the backend's closed `kind` enum to its translation
// key: "contradiction" -> Widerspruch/Contradiction, "superseded" ->
// überholt/superseded.
const CONFLICT_KIND_KEY: Record<MessageConflict['kind'], string> = {
    contradiction: 'conflictKindContradiction',
    superseded: 'conflictKindSuperseded',
};

// ConflictsDetails lists every reported conflict: the claim, the two cited
// files, the kind, and — only when `newer` is 'a' or 'b' (never 'unknown') —
// which file is the more recent one. `newer` resolves against fileA/fileB by
// the backend's fixed convention: 'a' -> fileA, 'b' -> fileB.
function ConflictsDetails({ conflicts, t }: { conflicts: MessageConflict[]; t: (key: string) => string }) {
    return (
        <div className="conflict-details">
            {conflicts.map((c, i) => {
                const newerFile = c.newer === 'a' ? c.fileA : c.newer === 'b' ? c.fileB : undefined;
                return (
                    <div key={i} className="conflict-item">
                        <div className="conflict-claim">{c.claim}</div>
                        <div className="conflict-files">{c.fileA} vs. {c.fileB}</div>
                        <div className="conflict-kind">{t(CONFLICT_KIND_KEY[c.kind])}</div>
                        {newerFile && <div className="conflict-newer">{t('conflictNewerPrefix')}: {newerFile}</div>}
                    </div>
                );
            })}
        </div>
    );
}

function MessageBubble({ agentChat, blockRemoteMedia, literalBrackets, noSourcesNote = true, message: rawMessage, readOnly = false, showCitations = true, isStreaming, awaitingDecision, isLatest = false, onPdfOpen, onEdit, onFork, onRegenerate, onRetrySend, onFeedback, isEditing, onEditCancel, onPreviewSource, onPreviewAttachment, onViewGraph, kbId, questionText, reasoningOpen = false, sourcesOpen = false, confidenceOpen = false, conflictsOpen = false, onToggleSection }: MessageBubbleProps) {
    const { t, language } = useTheme();
    // An answer without its citations for a caller who may not see them.
    // Everything below — rendering, copy and export — reads this one object.
    const message = useMemo(
        () => (showCitations || rawMessage.role !== 'ai' ? rawMessage : withoutCitations(rawMessage)),
        [rawMessage, showCitations],
    );
    const stopped = message.turnStatus === 'stopped';
    const turnNotice = turnNoticeKey(message.turnStatus, message.turnReason);
    const regenerate = message.turnStatus === 'failed' ? undefined : onRegenerate;
    // The turn's own text: a resumed agent answer shows the paused runs' text (carriedText) before it.
    const answerStarted = message.carriedText === undefined ? !!message.content : message.content.length > message.carriedText.length;
    const isThinking = Boolean(isStreaming && message.reasoning && !answerStarted);
    // A queued answer's work log says so in its header; nothing works on it yet.
    const queued = isQueuedAnswer(message);
    const workState = answerWorkState({ queued, waiting: awaitingDecision, streaming: isStreaming, turnStatus: message.turnStatus });
    const isMobile = useIsMobileContext();
    const reducedMotion = useReducedMotion();
    const [isHovered, setIsHovered] = useState(false);
    const [isFocused, setIsFocused] = useState(false);
    const [tapped, setTapped] = useState(false);
    // The tap that ends a long-press must not also toggle the footer.
    const menuClosedAtRef = useRef(0);
    const menuOpenRef = useRef(false);
    const handleMenuOpenChange = useCallback((open: boolean) => {
        menuOpenRef.current = open;
        if (!open) menuClosedAtRef.current = Date.now();
    }, []);
    // A popover opened from the answer actions keeps them shown while the
    // pointer is elsewhere.
    const [actionPopoverOpen, setActionPopoverOpen] = useState(false);
    const [touchFeedbackRequested, setTouchFeedbackRequested] = useState(false);
    const openedAction = useRef(false);
    const handleActionPopoverOpenChange = useCallback((open: boolean) => {
        if (!open && openedAction.current) setTouchFeedbackRequested(false);
        openedAction.current = open;
        setActionPopoverOpen(open);
    }, []);
    // §8 answer-footer expandable sections — state lives in the chat view, keyed
    // by messageSectionKey, so it survives remounts (see the props).
    const confOpen = confidenceOpen;
    const sourcesExpanded = sourcesOpen;
    const conflictsExpanded = conflictsOpen;
    const sectionKey = messageSectionKey(message);
    const toggleSection = useCallback((section: MessageSection) => {
        if (sectionKey) onToggleSection?.(sectionKey, section);
    }, [sectionKey, onToggleSection]);
    const bubbleRef = useRef<HTMLDivElement>(null);
    const contentRef = useRef<HTMLDivElement>(null);
    const negativeFeedbackRef = useRef<HTMLButtonElement>(null);

    // Close actions on outside click (mobile)
    useEffect(() => {
        if (!isMobile || !tapped) return;
        const handler = (e: MouseEvent) => {
            if (bubbleRef.current && !bubbleRef.current.contains(e.target as Node)) {
                setTapped(false);
            }
        };
        document.addEventListener('click', handler, true);
        return () => document.removeEventListener('click', handler, true);
    }, [isMobile, tapped]);

    const showActions = isMobile ? tapped : (isHovered || isFocused);
    // The footer shows on hover, focus inside the message or (touch) a tap, and
    // stays while a popover opened from it is open. On touch the actions are
    // not in it: they open from the long-press menu. The last message keeps it
    // at rest, and an expanded section (sources, confidence, conflicts) pins it
    // like a popover, so the toggle that closes it stays next to what it opened.
    const sectionExpanded = sourcesExpanded || confOpen || conflictsExpanded;
    const footerShown = readOnly || (isLatest && !isMobile) || actionPopoverOpen || touchFeedbackRequested || sectionExpanded || showActions;
    // The actions need the saved message: they appear once the answer is
    // saved (its aiMessageId arrives right after the last token), not at the
    // end of the turn — the checks after it (citations, fact check) can take
    // a while and join the footer when they finish.
    const actionsReady = !!message.id && !isTempMessageId(message.id);
    // A working agent's text is not the answer yet: it can still move into the
    // work log, and more follows. Its actions wait for the turn's end.
    const unfinished = !!agentChat && !!isStreaming && message.role === 'ai';
    // A question carries its bubble inside the row, with its action row below it.
    const isQuestion = message.role === 'user' && !message.isEnhanced;
    const revealClass = 'transition-[opacity,visibility] duration-150 motion-reduce:transition-none data-[revealed=false]:invisible data-[revealed=false]:opacity-0';

    // Citation pills are owned by MessageContent: a click there opens the
    // source popover, and the document is opened from inside it via
    // handleOpenSource below. MessageBubble deliberately holds no citation
    // click/keydown delegation of its own — two handlers on the same click
    // meant a pill both previewed and navigated.

    // openSourceByFile dispatches a citation/source open to the PDF viewer or
    // the text-preview handler, depending on file type.
    const openSourceByFile = useCallback((fileName: string, fileId?: string, firstPage = 1) => {
        if (!fileId) return;
        // A PDF opens at its first cited page; every other kind is resolved
        // by the preview handler (utils/previewKind).
        if (previewKindOf({ name: fileName }) === 'pdf' && onPdfOpen) onPdfOpen(fileId, fileName, firstPage);
        else if (onPreviewSource) onPreviewSource(fileId, fileName);
    }, [onPdfOpen, onPreviewSource]);

    // Opening a source needs a handler, and ChatView passes one only with
    // previewSources (the PDF viewer and the preview load the file).
    const canOpenSources = !!onPdfOpen || !!onPreviewSource;

    // Per-answer numbering of the cited sources (utils/sourceDisplay), shared
    // by the chips, the source list, the preview and the source panel.
    const citationModel = useMemo(() => buildCitationModel(message.content, message.sources), [message.content, message.sources]);
    const spans = useMemo(() => citationSpanMap(message.verification), [message.verification]);
    const suspect = useMemo(() => suspectCitations(message.verification), [message.verification]);

    // "In Quelle öffnen": the source panel next to the answer (chat view), or
    // the document itself where there is no panel (comparison view).
    const sourcePanel = useSourcePanel();
    // The same text MessageContent hands to addCitationRefs, so `occ` matches the chips.
    const markers = useMemo(() => citationMarkers(normalizeMathDelimiters(message.content), citationModel), [message.content, citationModel]);
    const openPanel = useCallback((source: CitedSource, passage: number, focus?: string, occ?: number) => {
        if (sourcePanel && sectionKey) {
            sourcePanel.open({
                messageKey: sectionKey, source, passage, spans, citing: citingTextByRaw(message.content), focus,
                model: citationModel, markers, occ,
            });
            return;
        }
        if (source.fileId) openSourceByFile(source.fileName, source.fileId, source.passages[passage]?.pages?.[0] || 1);
    }, [sourcePanel, sectionKey, spans, openSourceByFile, message.content, citationModel, markers]);
    const canOpenPanel = !!sourcePanel || canOpenSources;
    const handleOpenPanel = useCallback((n: number, raw: number, focus?: string, occ?: number) => {
        const source = citationModel.cited[n - 1];
        if (source) openPanel(source, Math.max(0, source.rawNumbers.indexOf(raw)), focus, occ);
    }, [citationModel, openPanel]);
    const panelTarget = sourcePanel?.target && sourcePanel.target.messageKey === sectionKey ? sourcePanel.target : null;
    const activeCitation = useMemo(() => (panelTarget
        ? { n: panelTarget.source.n, raw: panelTarget.source.rawNumbers[panelTarget.passage], occ: panelTarget.occ }
        : null), [panelTarget]);

    // "Alle N Quellen": opens the source list and brings it into view.
    const sourceListRef = useRef<HTMLDivElement>(null);
    const handleShowAllSources = useCallback(() => {
        if (!sourcesExpanded) toggleSection('sources');
        requestAnimationFrame(() => sourceListRef.current?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' }));
    }, [sourcesExpanded, toggleSection]);

    // If editing this message inline, show editor instead
    if (isEditing && message.role === 'user' && onEdit && onEditCancel && message.id) {
        return (
            <div style={{ alignSelf: 'flex-end', width: '100%', maxWidth: '85%' }}>
                <InlineMessageEditor
                    initialContent={message.content}
                    onSave={(newContent) => onEdit(message.id!, newContent)}
                    onCancel={onEditCancel}
                />
            </div>
        );
    }

    // Files attached to this question (chat attachments as context): the
    // composer's chips (DS AttachmentChip), read-only, above the bubble.
    // An agent chat question that called a skill (`/<command> …`): the skill
    // shows as the composer's chip above the bubble, the text without it.
    const skill = agentChat && isQuestion ? sentSkill(message.content) : null;
    const attachmentChips = ((message.attachments && message.attachments.length > 0) || skill) && (
        <ul
            aria-label={t(message.attachments?.length ? 'chatAttachmentsLabel' : 'agentSkills')}
            className="m-0 mb-1.5 flex max-w-full list-none flex-wrap justify-end gap-2 p-0"
        >
            {skill && <li className="flex min-w-0 max-w-full"><PromptInputChip icon={<SquareSlash />} label={skill.command} /></li>}
            {/* One preview card for the message's chips: it moves from chip to chip. */}
            <HoverPreviewGroup>
                {message.attachments?.map(a => (
                    <li key={a.userFileId} className="flex min-w-0 max-w-full flex-col items-end gap-0.5">
                        <AttachmentChipItem attachment={a} onOpen={onPreviewAttachment} />
                        {a.injectionFlag && <InjectionBadge detail={a.injectionDetail} />}
                    </li>
                ))}
            </HoverPreviewGroup>
        </ul>
    );

    const questionBody = (
        <>
            {skill ? skill.rest : message.content}
        </>
    );

    const submitFeedback = onFeedback ? (rating: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => {
        if (details) onFeedback(message.id!, rating, comment, details);
        else onFeedback(message.id!, rating, comment);
    } : undefined;

    return (
        <MessageContextMenu
            message={message}
            enabled={!readOnly && actionsReady && !unfinished && !message.isEnhanced}
            onOpenChange={handleMenuOpenChange}
            onOpenNegativeFeedback={onFeedback ? () => {
                if (isMobile) setTouchFeedbackRequested(true);
                requestAnimationFrame(() => negativeFeedbackRef.current?.click());
            } : undefined}
            onEdit={message.role === 'user' && onEdit ? () => onEdit(message.id!, message.content) : undefined}
            // Fork and regenerate start a new turn: not while this one still runs.
            onFork={message.role === 'ai' && onFork && !isLatest && !isStreaming ? () => onFork(message.id!) : undefined}
            onRegenerate={regenerate && !isStreaming ? () => regenerate(message.id!) : undefined}
            onFeedback={submitFeedback}
            onViewGraph={onViewGraph && citationModel.cited.length > 0 ? () => onViewGraph(message.id!) : undefined}
            contentRef={message.role === 'ai' ? contentRef : undefined}
            kbId={kbId}
            questionText={questionText}
        >
            <motion.div
                ref={bubbleRef}
                // Only a new turn enters. Saved rows replace the transcript skeleton at full opacity.
                initial={!reducedMotion && isTempMessageId(message.renderKey ?? message.id ?? '') && { opacity: 0, y: 10, scale: 0.99 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                transition={{ duration: 0.3, ease: "easeOut" }}
                className={`${isQuestion
                    ? 'message-question flex min-w-0 max-w-full flex-col items-end self-end'
                    : `message-bubble ${message.role === 'user' ? 'message-user' : 'message-ai'}`}${isMobile && !readOnly ? ' select-none' : ''}`}
                style={message.isEnhanced ? {
                    background: 'var(--msg-enhanced-bg)',
                    color: 'var(--msg-enhanced-text)',
                    fontStyle: 'italic',
                    fontSize: '0.9rem',
                    border: `1px dashed var(--msg-enhanced-border)`,
                    alignSelf: 'flex-end',
                    borderRadius: 'var(--shape-xl) var(--shape-xl) var(--shape-sm) var(--shape-xl)',
                    padding: '0.5rem 1rem'
                } : isQuestion ? undefined : { position: 'relative' as const }}
                onMouseEnter={isMobile || readOnly ? undefined : () => setIsHovered(true)}
                onMouseLeave={isMobile || readOnly ? undefined : () => setIsHovered(false)}
                onClick={isMobile && !readOnly ? (e) => {
                    // A tap on a control (or inside a popover or menu portalled from
                    // one) is that control's, not a tap on the message.
                    const target = e.target as Element;
                    if (!e.currentTarget.contains(target) || target.closest('button, a, input, textarea, [role="button"], [role="menuitem"]')) return;
                    if (menuOpenRef.current || Date.now() - menuClosedAtRef.current < 500) return;
                    setTapped(prev => {
                        const next = !prev;
                        if (next) {
                            triggerHaptic(HAPTIC_PATTERNS.reveal);
                        }
                        return next;
                    });
                } : undefined}
                onFocus={isMobile || readOnly ? undefined : () => setIsFocused(true)}
                onBlur={isMobile || readOnly ? undefined : () => setIsFocused(false)}
                tabIndex={readOnly ? undefined : 0}
            >
                {message.role === 'ai' ? (
                    // Inert wrapper. It used to be role="button" tabIndex={0} purely to
                    // carry the citation click/keydown delegation, which made screen
                    // readers announce the entire answer as a single button. Citation
                    // pills are individually focusable buttons now, so nothing here
                    // needs button semantics.
                    <div ref={contentRef} style={{ minWidth: 0 }}>
                        <MessageContent
                            literalBrackets={literalBrackets}
                            blockRemoteMedia={blockRemoteMedia}
                            content={message.content}
                            answerStarted={answerStarted}
                            agentChat={agentChat}
                            reasoning={message.reasoning}
                            isThinking={isThinking}
                            workState={workState}
                            sources={message.sources}
                            citationModel={citationModel}
                            suspectCitations={suspect}
                            citationSpans={spans}
                            activeCitation={activeCitation}
                            onOpenPanel={canOpenPanel ? handleOpenPanel : undefined}
                            onShowAllSources={citationModel.cited.length > 0 ? handleShowAllSources : undefined}
                            trajectory={message.trajectory}
                            flaggedClaims={flaggedClaimsFor(message.verification)}
                            reasoningOpen={reasoningOpen}
                            onToggleReasoning={() => toggleSection('reasoning')}
                        />
                        {!!message.attachments?.length && <AgentFiles files={message.attachments} inline />}
                    </div>
                ) : isQuestion ? (
                    <>
                        {attachmentChips}
                        {(!skill || skill.rest) && <div className="message-bubble message-user">
                            {questionBody}
                        </div>}
                        {/* Under the bubble, shown with the other controls (hover,
                            focus, tap): the question's time and actions. */}
                        {((actionsReady && !isMobile) || message.createdAt) && (
                            <div
                                data-testid="question-actions"
                                data-revealed={footerShown}
                                // The row is as tall as its buttons from the start: copy
                                // and edit appear only once the server confirms the
                                // question (a real id, seconds after sending), and a row
                                // growing then made the question jump.
                                className={`mt-1 flex items-center justify-end gap-1 ${isMobile ? '' : 'min-h-8'} ${revealClass}`}
                            >
                                {/* When the question was asked — the day stands on the separator above. */}
                                {message.createdAt && (
                                    <time dateTime={message.createdAt} className="mr-1 text-xs tabular-nums text-on-surface-variant">
                                        {formatMessageTime(message.createdAt, language)}
                                    </time>
                                )}
                                {!readOnly && actionsReady && !isMobile && (
                                    <MessageActions
                                        message={message}
                                        canCopy
                                        onEdit={onEdit ? () => onEdit(message.id!, message.content) : undefined}
                                    />
                                )}
                            </div>
                        )}
                    </>
                ) : <>{attachmentChips}{questionBody}</>}

                {message.id && onRetrySend && (
                    <Button type="button" size="sm" variant="outline" onClick={() => onRetrySend(message.id!)}>
                        {t('chatTurnRetry')}
                    </Button>
                )}

                {/* A failed answer says why and offers a retry, outside the work log's fold.
                    A stopped one needs no notice: its work log's header says so
                    ("Nach 12 Sek. gestoppt"), and the user writes a follow-up. */}
                {message.role === 'ai' && turnNotice && !stopped && (
                    <Alert tone="error" role="status">
                        <AlertDescription>{t(turnNotice)}</AlertDescription>
                        {message.id && (
                            <AlertAction>
                                <Button type="button" size="sm" variant="outline" disabled={!onRegenerate}
                                    onClick={() => onRegenerate?.(message.id!)}>
                                    {t('chatTurnRetry')}
                                </Button>
                            </AlertAction>
                        )}
                    </Alert>
                )}

                {/* §8 answer footer: shown on hover, focus inside the answer or a tap,
                    keeping its space while hidden. The source list and the actions wait for
                    the saved answer; checks join as they arrive. */}
                {message.role === 'ai' && !message.isEnhanced && !awaitingDecision && (!isStreaming || message.content || message.reasoning) && (
                    <Sources
                        className="mb-0"
                        open={sourcesExpanded}
                        onOpenChange={(open) => { if (open !== sourcesExpanded) toggleSection('sources'); }}
                    >
                        <MessageToolbar
                            data-testid="answer-footer"
                            data-revealed={footerShown}
                            className={`mt-2 min-h-8 flex-wrap justify-start gap-1 ${revealClass}`}
                        >
                            {/* The source list joins the footer with the saved answer, not
                                while the text still streams. */}
                            {!actionsReady ? null : citationModel.cited.length > 0 ? (
                                <SourcesTrigger count={citationModel.cited.length}>
                                    <FileText className="size-4" aria-hidden="true" />
                                    <span className="font-medium">{t('answerSourcesToggle')} · {citationModel.cited.length}</span>
                                    <ChevronDown className="size-4 transition-transform motion-reduce:transition-none group-data-[state=open]:rotate-180" aria-hidden="true" />
                                </SourcesTrigger>
                            ) : turnNotice || !noSourcesNote ? null : (
                                // An answer without a cited source (a follow-up question, say).
                                // Not under a stopped or failed answer: its notice says why it ended.
                                <Badge appearance="text" tone="neutral" data-testid="no-sources">
                                    <Info className="size-3.5" aria-hidden="true" />
                                    {t('noMatchingSources')}
                                </Badge>
                            )}
                            {message.verification != null && hasFactcheckOutput(message.verification) && (
                                <ConfidenceChip
                                    verification={message.verification}
                                    t={t}
                                    open={confOpen}
                                    onToggle={() => toggleSection('confidence')}
                                />
                            )}
                            {message.conflicts != null && message.conflicts.length > 0 && (
                                <ConflictsChip
                                    count={message.conflicts.length}
                                    t={t}
                                    open={conflictsExpanded}
                                    onToggle={() => toggleSection('conflicts')}
                                />
                            )}
                            {/* Shown once the answer is saved — not during generation;
                                sources and checks join the footer as they
                                arrive. While the turn's checks still run, the actions
                                that start a new turn wait for it. An answer with a
                                stored id but no text yet (a detached turn) has none. */}
                            {!readOnly && actionsReady && (!isMobile || touchFeedbackRequested) && !unfinished && !(isStreaming && !message.content) && (
                                <div data-testid="answer-actions" className="min-w-0">
                                    <MessageActions
                                        message={message}
                                        turnRunning={!!isStreaming}
                                        negativeFeedbackRef={negativeFeedbackRef}
                                        // Branching from the last answer would copy the whole chat:
                                        // the action is offered on earlier answers only.
                                        onFork={!isMobile && onFork && !isLatest ? () => onFork(message.id!) : undefined}
                                        onRegenerate={!isMobile && regenerate ? () => regenerate(message.id!) : undefined}
                                        onFeedback={submitFeedback}
                                        onViewGraph={!isMobile && onViewGraph && citationModel.cited.length > 0 ? () => onViewGraph(message.id!) : undefined}
                                        onPopoverOpenChange={handleActionPopoverOpenChange}
                                        kbId={kbId}
                                        questionText={questionText}
                                        contentRef={isMobile ? undefined : contentRef}
                                    />
                                </div>
                            )}
                        </MessageToolbar>

                        {confOpen && message.verification != null && (
                            <ConfidenceDetails verification={message.verification} t={t} />
                        )}

                        {conflictsExpanded && message.conflicts != null && message.conflicts.length > 0 && (
                            <ConflictsDetails conflicts={message.conflicts} t={t} />
                        )}

                        {actionsReady && citationModel.cited.length > 0 && (
                            <SourcesContent className="w-full" ref={sourceListRef}>
                                <SourceList
                                    sources={citationModel.cited}
                                    activeN={activeCitation?.n ?? null}
                                    onOpen={canOpenPanel ? (source) => openPanel(source, 0) : undefined}
                                />
                            </SourcesContent>
                        )}
                    </Sources>
                )}

            </motion.div>
        </MessageContextMenu>
    );
}

export default memo(MessageBubble);
