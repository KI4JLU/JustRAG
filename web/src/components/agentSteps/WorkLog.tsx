import { forwardRef, memo, useCallback, useContext, useId, useMemo, useState, type ReactNode } from 'react';
import {
    BookOpen, CalendarClock, Cpu, ChevronRight, CircleCheck, Dot, FileSearch, ListTree, Network, Paperclip, PenLine, Scale, Search,
    Signpost, Terminal, TriangleAlert, Users, Wrench, type LucideIcon, type LucideProps,
} from 'lucide-react';
import {
    Badge, ChainOfThought, ChainOfThoughtContent, ChainOfThoughtSearchResult,
    ChainOfThoughtSearchResults, ChainOfThoughtStep, Collapsible, CollapsibleTrigger, Shimmer,
    type ChainOfThoughtStepStatus,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { formatDate } from '../../utils/dates';
import type { ToolApproval, TrajectoryEvent } from '../../types';
import { buildSteps, groupSteps, summarizeSteps, type Step, type StepKind, type StepStatus } from './buildSteps';
import { WorkStartContext, useElapsed } from './workTime';
import { PendingStepContext, StepApprovalsContext } from './approvals';
import { ToolCodeDetail } from './toolCode';
import { CODE_TOOLS, ToolCodeContext } from './toolCodeContext';
import { WORK_STATE_KEY, WorkCompactingContext, isUnsettled, rowOpen, workHeader, type WorkState } from './workState';

// The DS step takes an icon component; a warning step's icon is the amber triangle.
const WarningIcon = forwardRef<SVGSVGElement, LucideProps>(({ className, ...props }, ref) => (
    <TriangleAlert ref={ref} className={`${className ?? ''} text-warning`} {...props} />
)) as LucideIcon;
WarningIcon.displayName = 'WarningIcon';

const KIND_ICON: Record<StepKind, LucideIcon> = {
    // A neutral system mark for the model's reasoning, not a brain: the log describes system steps.
    thinking: Cpu,
    plan: ListTree,
    search: Search,
    decision: Signpost,
    answer: CircleCheck,
    refine: PenLine,
    team: Users,
    tool: Wrench,
    graph: Network,
    check: Scale,
    read: BookOpen,
    listing: CalendarClock,
    attachment: Paperclip,
    other: Dot,
};

// The DS status per step status: the DS tints the icon (failed red, waiting amber, muted when declined or stopped).
const DS_STATUS: Record<StepStatus, ChainOfThoughtStepStatus> = {
    running: 'active', waiting: 'waiting', done: 'complete', failed: 'failed', declined: 'declined', stopped: 'stopped',
};

// A tool whose row has an icon of its own; the others keep the kind's wrench.
const TOOL_ICON: Record<string, LucideIcon> = { code_exec: Terminal, run_skill_script: Terminal };

function iconFor(step: Step): LucideIcon {
    // A failed or declined call says so in its title and icon tint, not with the warning triangle.
    if (step.warning && step.status === 'done') return WarningIcon;
    if (step.tool && TOOL_ICON[step.tool]) return TOOL_ICON[step.tool];
    return step.kind === 'search' && step.files?.length ? FileSearch : KIND_ICON[step.kind];
}

function hasDetail(step: Step): boolean {
    return !!(step.thinking || step.rationale || step.queries?.length || step.files?.length || step.lines?.length || step.diff?.length);
}

function StepDetail({ step, renderReasoning }: { step: Step; renderReasoning?: (text?: string) => ReactNode }) {
    const { t } = useTheme();
    if (step.thinking) return <>{renderReasoning?.(step.text)}</>;
    return (
        <>
            {step.queries && step.queries.length > 0 && (
                <ul className="m-0 list-disc space-y-1 pl-4">
                    {step.queries.map((q, i) => <li key={i}>{q}</li>)}
                </ul>
            )}
            {step.rationale && <p className="m-0">{step.rationale}</p>}
            {step.files && step.files.length > 0 && (
                <div className="space-y-1">
                    <p className="m-0">{t('stepFiles')}</p>
                    <ChainOfThoughtSearchResults>
                        {step.files.map(f => <ChainOfThoughtSearchResult key={f}>{f}</ChainOfThoughtSearchResult>)}
                    </ChainOfThoughtSearchResults>
                </div>
            )}
            {step.diff && step.diff.length > 0 && (
                <p data-testid="refine-diff" className="m-0 leading-relaxed break-words">
                    {step.diff.map((c, i) => {
                        if (c.kind === 'added') {
                            return <mark key={i} title={t('stepRefineAdded')} className="rounded-sm bg-warning-container px-0.5 text-on-surface">{c.text}</mark>;
                        }
                        if (c.kind === 'removed') return <del key={i}>{c.text}</del>;
                        return <span key={i}>{c.text}</span>;
                    })}
                </p>
            )}
            {step.lines?.map((l, i) => <p key={i} className="m-0">{l}</p>)}
        </>
    );
}

interface StepRowProps {
    step: Step;
    approval?: ToolApproval;
    open: boolean;
    onOpenChange: (key: string, open: boolean) => void;
    /** Only a row that arrived while this log was on screen fades in. */
    appear: boolean;
    /** Thinking rows only: their detail is the rendered reasoning. */
    renderReasoning?: (text?: string) => ReactNode;
}

/**
 * One step: a fixed icon lane, then its line — title, the approval badge of a
 * decided call, then the summary (a thinking row: its trace line is the title) —
 * and its detail, folded under the line.
 */
const StepRow = memo(function StepRow({ step, approval, open, onOpenChange, appear, renderReasoning }: StepRowProps) {
    const { t } = useTheme();
    // A thinking row's line is its title (the trace itself); its detail holds the whole stretch.
    const line = step.thinking ? undefined : step.summary;
    // Open, a thinking row's text stands below it in full: the title names the step instead of repeating it.
    const title = step.thinking && open && hasDetail(step) ? t(step.status === 'running' ? 'stepThinkingLive' : 'stepThinking') : step.title;
    const label = (
        <span className="flex min-w-0 items-center gap-2">
            {/* The summary gives way first; the title only once the summary is gone (a phone, a long badge). */}
            <span className="min-w-0 shrink-[0.01] truncate text-on-surface">{step.status === 'running' ? <Shimmer as="span" duration={1.5}>{title}</Shimmer> : title}</span>
            {approval && <Badge className="shrink-0" tone={approval.approved ? 'success' : 'error'}>
                {t(!approval.approved ? 'agentDenied' : approval.scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce')}
            </Badge>}
            {step.badge && <Badge className="shrink-0" tone={step.badge.tone}>{step.badge.text}</Badge>}
            {line && <span className="min-w-0 truncate">{line}</span>}
        </span>
    );
    // A code call that ran (or was refused) shows its code, loaded when the row is opened.
    const loadCode = useContext(ToolCodeContext);
    const code = !!loadCode && !!step.toolCallId && CODE_TOOLS.has(step.tool ?? '') && step.status !== 'running' && step.status !== 'waiting';
    const detail = hasDetail(step) || code;
    return (
        // The fade-in is the app's (.agent-step, index.css): the DS ships no animation utilities.
        <ChainOfThoughtStep className={appear ? 'agent-step' : undefined} data-stage={step.stage} data-step-status={step.status} icon={iconFor(step)} label={label}
            status={DS_STATUS[step.status]} appear={appear} collapsible={detail}
            open={detail ? open : undefined} onOpenChange={detail ? (next: boolean) => onOpenChange(step.key, next) : undefined}>
            {detail && (
                <div className="space-y-2 text-xs text-on-surface-variant">
                    <StepDetail step={step} renderReasoning={renderReasoning} />
                    {code && <ToolCodeDetail toolCallId={step.toolCallId!} />}
                </div>
            )}
        </ChainOfThoughtStep>
    );
}, (a, b) => a.open === b.open && a.approval === b.approval && a.appear === b.appear && a.onOpenChange === b.onOpenChange
    && a.renderReasoning === b.renderReasoning && sameStep(a.step, b.step));

const SCALARS = ['key', 'status', 'title', 'summary', 'text', 'rationale', 'warning', 'stage', 'kind'] as const;

/** Whether a rebuilt row shows the same as before: one streamed event rebuilds every row, only the changed ones render. */
function sameStep(a: Step, b: Step): boolean {
    if (a === b) return true;
    if (SCALARS.some(k => a[k] !== b[k])) return false;
    const list = (x?: readonly unknown[]) => (x ? x.length + ':' + x.map(v => (typeof v === 'string' ? v : JSON.stringify(v))).join('\u0000') : '');
    if (a.badge?.text !== b.badge?.text || a.badge?.tone !== b.badge?.tone) return false;
    return list(a.queries) === list(b.queries) && list(a.files) === list(b.files) && list(a.lines) === list(b.lines) && list(a.diff) === list(b.diff);
}

export interface WorkLogProps {
    trajectory?: TrajectoryEvent[];
    reasoning?: string;
    /** The answer's turn state (answerWorkState). */
    state: WorkState;
    /** The reasoning is still streaming. */
    thinkingLive?: boolean;
    /** Whether the steps are unfolded: the caller applies the folding rule (logOpenByDefault), see MessageContent. */
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** Thinking as rendered markdown: a row's own text, else the answer's reasoning. */
    renderReasoning: (text?: string) => ReactNode;
}

/**
 * The work log above an answer, the same in every chat (topic chat, agent
 * chat, role preview): one header — the time, then the state or what the
 * steps did — and below it the steps (buildSteps), each a row with its
 * lifecycle status and its detail folded under it.
 *
 * Folding (workState): open while the turn works and the answer has not
 * started, and while it waits for a decision; folded under the header once
 * settled. What needs the reader — the pending request card — stands below
 * the log, outside the fold.
 *
 * Stability: rows keep their keys, the icon lane is fixed, only rows that
 * arrive while the log is on screen fade in, and the header is one line
 * whose text changes in place.
 */
export function WorkLog({ trajectory, reasoning, state, thinkingLive, open, onOpenChange, renderReasoning }: WorkLogProps) {
    const { t, language } = useTheme();
    const contentId = useId();
    const approvals = useContext(StepApprovalsContext);
    const pending = useContext(PendingStepContext);
    const provided = useContext(WorkStartContext);
    const compacting = useContext(WorkCompactingContext) && state === 'working';
    // A working log without a start from its chat (a turn running since before a reload) counts from its first render.
    const [mountedAt] = useState(() => Date.now());
    const elapsed = useElapsed(state === 'working' ? provided ?? mountedAt : null);
    const steps = useMemo(
        () => buildSteps(trajectory, reasoning, t, {
            thinkingLive, live: state === 'working', ended: state === 'stopped' || state === 'failed' ? state : undefined,
            approvals: approvals ?? undefined, waiting: pending?.toolCallIds,
            // Waiting, and the decision's calls are not loaded yet: an open call waits.
            paused: state === 'waiting' && !pending?.toolCallIds.size,
            formatDate: iso => formatDate(iso, language),
        }),
        [trajectory, reasoning, t, thinkingLive, state, approvals, pending?.toolCallIds, language],
    );

    const settled = !isUnsettled(state);
    // A settled log groups consecutive calls of one tool (groupSteps); a decided call keeps its own row and badge.
    const rows = useMemo(
        () => (settled ? groupSteps(steps, t, s => !!s.toolCallId && !!approvals?.get(s.toolCallId)) : steps),
        [settled, steps, t, approvals],
    );
    // Rows on screen at the first render do not animate; rows that come later do, once:
    // folding the log makes every row it holds quiet, so reopening it shows them without a fade.
    const [quietKeys, setQuietKeys] = useState<ReadonlySet<string>>(() => new Set(rows.map(s => s.key)));
    // Rows that were live while this log was on screen: their detail is open until the turn settles.
    // Kept from earlier renders by setting state while rendering (React's "previous render" pattern),
    // so a row is open in the same frame it becomes live.
    const [liveKeys, setLiveKeys] = useState<ReadonlySet<string>>(() => new Set());
    const [choices, setChoices] = useState<ReadonlyMap<string, boolean>>(() => new Map());
    // Thinking is not among them: it shows its live line in the row instead, so no stretch of
    // text opens and folds again under the rows that follow.
    const nowLive = settled ? [] : steps.filter(s => !s.thinking && (s.status === 'running' || s.status === 'waiting') && !liveKeys.has(s.key));
    if (nowLive.length > 0) setLiveKeys(new Set([...liveKeys, ...nowLive.map(s => s.key)]));
    // The turn settling makes the log forget the live rows and the reader's toggles of the live phase:
    // it reads as stored, the same as after a reload.
    const [wasSettled, setWasSettled] = useState(settled);
    if (wasSettled !== settled) {
        setWasSettled(settled);
        if (settled) {
            setLiveKeys(new Set());
            setChoices(new Map());
        }
    }
    const toggleRow = useCallback((key: string, next: boolean) => {
        setChoices(prev => new Map(prev).set(key, next));
    }, []);

    const storedMs = trajectory?.find(e => e.stage === 'agent_worked')?.duration_ms;
    const header = workHeader(state, state === 'working' ? elapsed ?? 0 : storedMs, t);
    // A settled log without a time (stored before it existed) still names its steps; only thinking reads "Analysiert".
    const summary = settled ? summarizeSteps(steps, t) || (header || steps.length === 0 ? '' : t(steps.every(s => s.thinking) ? 'stepThinking' : 'workLogToggle')) : '';
    const card = pending?.card;
    if (steps.length === 0 && !header) return card ? <div className="mb-4">{card}</div> : null;

    const shown = steps.length > 0 && open;
    if (!shown && rows.some(s => !quietKeys.has(s.key))) setQuietKeys(new Set([...quietKeys, ...rows.map(s => s.key)]));
    const headerText = (
        <span className="min-w-0 truncate tabular-nums" role={state === 'queued' ? 'status' : undefined}>
            {state === 'working'
                ? <Shimmer as="span" duration={1}>{compacting ? `${header ?? ''} · ${t(WORK_STATE_KEY.compacting)}` : header ?? ''}</Shimmer>
                : [header, summary].filter(Boolean).join(' · ')}
        </span>
    );
    const headerClass = 'flex w-full min-w-0 items-center gap-2 text-left text-sm text-on-surface-variant';
    return (
        <ChainOfThought className="mb-4" data-testid="work-log" data-state={state} open={shown}>
            {steps.length === 0 ? <div className={headerClass} data-testid="work-log-header">{headerText}</div> : (
                <Collapsible open={shown} onOpenChange={onOpenChange}>
                    <CollapsibleTrigger
                        data-testid="work-log-header"
                        aria-controls={shown ? contentId : undefined}
                        className={`group ${headerClass} rounded-action transition-colors hover:text-on-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-surface`}
                    >
                        {headerText}
                        <ChevronRight aria-hidden="true" className="size-4 shrink-0 transition-transform motion-reduce:transition-none group-data-[state=open]:rotate-90" />
                    </CollapsibleTrigger>
                </Collapsible>
            )}
            {steps.length > 0 && (
                <ChainOfThoughtContent id={contentId} className="agent-steps-content">
                    {rows.map(step => (
                        <StepRow key={step.key} step={step} approval={step.toolCallId ? approvals?.get(step.toolCallId) : undefined}
                            open={rowOpen(choices.get(step.key), liveKeys.has(step.key), state)} onOpenChange={toggleRow}
                            appear={!quietKeys.has(step.key)} renderReasoning={step.thinking ? renderReasoning : undefined} />
                    ))}
                </ChainOfThoughtContent>
            )}
            {card && <div className="mt-3" data-testid="work-log-request">{card}</div>}
        </ChainOfThought>
    );
}
