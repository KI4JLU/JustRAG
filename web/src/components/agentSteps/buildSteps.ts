import type { AgentTodo, DiffChunk, TrajectoryEvent } from '../../types';
import { fillTemplate } from '../../utils/sourceDisplay';
import { TODO_ROW, TODO_TOOL } from './todos';
import { BASH_TOOL, SEND_FILE_TOOL, bashRow } from './workspaceSteps';
import { ASK_TOOL, askRow } from './questions';
import { AGENT_TOOL, isSubagentTool, splitNested } from './subagents';

/** The search tool: an agent chat's search names the topics it searched (Atlas#357). */
export const KB_SEARCH_TOOL = 'kb_search';

/**
 * The agent step timeline's rows, built from an answer's trajectory (the
 * `agentTrajectory` events, live or stored) and its reasoning. Pure, so the
 * mapping from backend codes to readable rows is testable on its own.
 *
 * Rules:
 * - One row per step, in the order the backend emitted them. The model's
 *   thinking is one of them, at the `reasoning` marker the backend stores
 *   (and useChatStream inserts live) where the reasoning began.
 * - Every stage, decision and outcome code maps to a translated title; no
 *   internal id reaches the reader. A code this file does not know renders
 *   as a generic "intermediate step".
 * - Housekeeping that says nothing to the reader is not a row: a CRAG
 *   "proceed", the routing-policy and tool-route bookkeeping, a graph lookup
 *   that matched nothing, the planner's "starting" placeholder once the plan
 *   is there.
 * - A round or hop announced at its start and reported at its end (same
 *   stage and step) is one row; so is the standard path's search with the
 *   passages compression dropped afterwards, and an answer-time tool call
 *   with its result.
 * - The agent's task list (TodoWrite) is one row, where the agent first set
 *   it, holding the list its last update set (foldTodos); while the turn
 *   works the log shows that list under its header instead.
 * - A sub-agent (Agent, delegate_) is one row; its own steps are the row's
 *   `children`, built by the same rules, and count nowhere else.
 * - Every row has a lifecycle status (StepStatus). A tool's title comes from
 *   one verb table (TOOL_VERBS) and its tense follows the status: "Sucht im
 *   Web …" while it runs, "Im Web gesucht" once done, "Websuche
 *   fehlgeschlagen" / "abgelehnt" / "abgebrochen" / "wartet auf Freigabe".
 */

export type StepKind =
    | 'thinking' | 'note' | 'plan' | 'search' | 'decision' | 'answer' | 'refine' | 'team'
    | 'tool' | 'subagent' | 'graph' | 'check' | 'read' | 'listing' | 'attachment' | 'other';

/**
 * Where a step is: `running` now, `waiting` for the user's decision (an
 * approval), or settled — `done`, `failed`, `declined` (the user refused the
 * call) or `stopped` (the turn ended before the step did).
 */
export type StepStatus = 'running' | 'waiting' | 'done' | 'failed' | 'declined' | 'stopped';

export interface Step {
    key: string;
    status: StepStatus;
    /** The backend stage, kept for a data attribute only. */
    stage: string;
    kind: StepKind;
    /** A warning icon: the step limited or degraded the answer. */
    warning: boolean;
    title: string;
    /** One line after the title, truncated by the row. */
    summary?: string;
    queries?: string[];
    /** File names of the step's retrieved chunks (deduplicated). */
    files?: string[];
    /** Natural-language reasoning (planner rationale, team router). */
    rationale?: string;
    /** Further detail lines. */
    lines?: string[];
    diff?: DiffChunk[];
    /** The thinking row: its detail is the reasoning text. */
    thinking?: boolean;
    /** A thinking row's own text (one stretch); a legacy thinking row shows the answer's reasoning. */
    text?: string;
    /** A note (kind 'note') too long to stand in its row: it folds under its first line. */
    long?: boolean;
    /** A tool call's id: the row shows the call's approval. */
    toolCallId?: string;
    /** A tool row's tool name, for its title. */
    tool?: string;
    /** The verb-table key when it is not the tool's name (a Bash call, by what it does). */
    verb?: string;
    /** A tool row's outcome once its result came: `done` or `failed`. */
    outcome?: 'done' | 'failed';
    /** A row whose own work is not finished (no result, no end event yet). */
    open?: boolean;
    /** A group row (groupSteps): how many calls it stands for. */
    group?: number;
    /** A resolved request's outcome, shown as a badge after the title (a dead end the user answered). */
    badge?: { text: string; tone: 'success' | 'neutral' };
    /** The task list row (foldTodos): the agent's current list. A TodoWrite call row carries the list it set. */
    todos?: AgentTodo[];
    /** An AskUserQuestion row: its questions and the user's answer to each. */
    questions?: string[];
    answers?: Record<string, string>;
    /** A sub-agent row: the steps of its own work. */
    children?: Step[];
}

type T = (key: string) => string;

const REASONING_STAGE = 'reasoning';
const POST_ANSWER_STAGES = new Set(['refine_start', 'refine_complete', 'answer_degenerate_guard']);
const MERGED_STAGES = new Set(['iterate', 'hop', 'search', 'retrieval']);
const TOOL_RESULT = new Set(['agent_tool_call_result', 'agent_tool_call_failed']);

/** "{n} Schritte" with the count filled in. */
function tf(t: T, key: string, values: Record<string, string | number>): string {
    return fillTemplate(t(key), values);
}

/** A count label: the key's `…One` form for exactly one. */
function tn(t: T, key: string, n: number): string {
    return n === 1 ? t(`${key}One`) : tf(t, key, { n });
}

function queriesOf(e: TrajectoryEvent): string[] {
    if (e.queries && e.queries.length > 0) return e.queries;
    return e.query ? [e.query] : [];
}

function filesOf(e: TrajectoryEvent): string[] {
    return [...new Set((e.chunks ?? []).map(c => c.file_name).filter(Boolean))];
}

function quoted(qs: string[]): string {
    return qs.map(q => `„${q}“`).join(' · ');
}

/** The names of the topics a search went through, as far as they are known. */
function searchedTopics(ids: string[] | undefined, topicName?: (id: string) => string | undefined): string | undefined {
    const names = (ids ?? []).flatMap(id => topicName?.(id) ?? []);
    return names.length > 0 ? names.join(', ') : undefined;
}

function findingsText(t: T, e: TrajectoryEvent): string | undefined {
    if (typeof e.findings !== 'number') return undefined;
    return e.findings > 0 ? tn(t, 'stepNewFindings', e.findings) : t('stepNoNewFindings');
}

function join(...parts: (string | undefined)[]): string | undefined {
    const kept = parts.filter((p): p is string => !!p);
    return kept.length > 0 ? kept.join(' · ') : undefined;
}

/** The first line of the reasoning, without markdown markers. */
export function firstLine(text: string): string {
    const line = text.split('\n').map(l => l.trim()).find(l => l.length > 0) ?? '';
    return line.replace(/^(#{1,6}\s+|[-*+]\s+|>\s+|\d+[.)]\s+)/, '').replace(/[*_`]/g, '');
}

/** A tool's three forms: while it runs, once done, and its name for the other states. */
interface ToolVerbs { running: string; done: string; noun: string }

function verbs(stem: string): ToolVerbs {
    return { running: `${stem}Running`, done: `${stem}Done`, noun: stem };
}

/** The one verb table: per tool, the translation keys of its three forms. */
export const TOOL_VERBS: Record<string, ToolVerbs> = {
    kb_search: verbs('verbKbSearch'),
    topic_search: verbs('verbTopicSearch'),
    recommend_topic: verbs('verbRecommendTopic'),
    graph_search: verbs('verbGraphSearch'),
    web_search: verbs('verbWebSearch'),
    recent_documents: verbs('verbRecentDocuments'),
    table_query: verbs('verbTable'),
    sql_query: verbs('verbTable'),
    keyword_search: verbs('verbKeywordSearch'),
    chunk_read: verbs('verbChunkRead'),
    document_outline: verbs('verbOutline'),
    count_mentions: verbs('verbCountMentions'),
    calculator: verbs('verbCalculator'),
    memory_read: verbs('verbMemoryRead'),
    memory_write: verbs('verbMemoryWrite'),
    code_exec: verbs('verbCodeExec'),
    web_fetch: verbs('verbWebFetch'),
    run_skill_script: verbs('verbSkillScript'),
    Read: verbs('verbReadFile'),
    Glob: verbs('verbGlob'),
    Grep: verbs('verbGrep'),
    Write: verbs('verbWriteFile'),
    Edit: verbs('verbEditFile'),
    [SEND_FILE_TOOL]: verbs('verbSendFile'),
    [BASH_TOOL]: verbs('verbFiles'),
    [`${BASH_TOOL}:mkdir`]: verbs('verbMkdir'),
    [`${BASH_TOOL}:rm`]: verbs('verbRm'),
    [`${BASH_TOOL}:ls`]: verbs('verbLs'),
    [TODO_TOOL]: verbs('verbTodo'),
    [ASK_TOOL]: verbs('verbAskUser'),
    [AGENT_TOOL]: verbs('verbAgent'),
};

const GENERIC_VERBS = verbs('verbTool');
const STATUS_TITLE: Partial<Record<StepStatus, string>> = {
    failed: 'stepStatusFailed', declined: 'stepStatusDeclined', stopped: 'stepStatusStopped', waiting: 'stepStatusWaiting',
};

/** A tool's name (the details sheet), or the raw name for a tool the table does not know. */
export function toolNoun(t: T, tool: string): string {
    return TOOL_VERBS[tool] ? t(TOOL_VERBS[tool].noun) : tool;
}

// A plugin's sub-agent or connector tool: delegate_<name>_<hash>, mcp_<name>_<hash>.
const PLUGIN_TOOL = /^(delegate|mcp)_([a-zA-Z0-9_-]{1,30})_[0-9a-f]{20}$/;

/** A tool row's title for its status, from the verb table. */
export function toolTitle(t: T, tool: string, status: StepStatus): string {
    const plugin = PLUGIN_TOOL.exec(tool);
    const forms = TOOL_VERBS[tool] ?? (plugin ? verbs(plugin[1] === 'delegate' ? 'verbSubagent' : 'verbConnector') : GENERIC_VERBS);
    const name: Record<string, string> = plugin ? { name: plugin[2] } : {};
    const statusKey = STATUS_TITLE[status];
    if (statusKey) return tf(t, statusKey, { name: tf(t, forms.noun, name) });
    return tf(t, status === 'running' ? forms.running : forms.done, name);
}

const WARNING_OUTCOMES = new Set([
    'abstained', 'plan_error', 'iter_error', 'budget_exhausted', 'budget_exceeded', 'judge_error', 'search_error',
]);

function answerSummary(t: T, e: TrajectoryEvent): string | undefined {
    const rounds = e.step && e.step > 1 ? e.step : undefined;
    switch (e.decision) {
        case 'answered_after_iter':
            return rounds ? tf(t, 'stepAnswerRounds', { n: rounds }) : undefined;
        case 'early_stop_sufficient':
        case 'early_stop_no_query':
            return join(t('stepAnswerSufficient'), rounds ? tf(t, 'stepAnswerHops', { n: rounds }) : undefined);
        case 'early_stop_plateau':
            return t('stepAnswerPlateau');
        case 'no_progress':
        case 'early_stop_no_progress':
            return t('stepAnswerNoProgress');
        case 'max_iter_reached':
        case 'max_hops_reached':
            return t('stepAnswerLimit');
        case 'budget_exhausted':
        case 'budget_exceeded':
            return t('stepBudget');
        case 'plan_error':
        case 'iter_error':
        case 'judge_error':
        case 'search_error':
            return t('stepAnswerError');
        default:
            return undefined;
    }
}

/**
 * The row for one event, or null when the event is housekeeping. teamTurn
 * says the turn was a team's (its hops are specialists, not searches).
 */
function stepFor(t: T, e: TrajectoryEvent, key: string, teamTurn: boolean, hasLaterPlan: boolean, fmtDate: (iso: string) => string, topicName?: (id: string) => string | undefined): Step | null {
    const base = { key, stage: e.stage, warning: false, status: 'done' as StepStatus };
    const queries = queriesOf(e);
    const files = filesOf(e);
    switch (e.stage) {
        case 'agent_worked':
            // The time the agent worked: the header says it (AgentSteps), it is not a row.
            return null;
        case 'agent_note': {
            // What the agent told the user before it worked on: a short one stands in full, a long one folds.
            const text = e.text ?? '';
            return { ...base, kind: 'note', title: traceTitle(firstLine(text)), text, long: text.length > NOTE_CHARS };
        }
        case 'agent_skill_load':
            // A skill of a plugin, loaded by the agent: the skill's name is the step's one line.
            return { ...base, kind: 'tool', title: t('pluginSkillLoad'), summary: e.query || undefined };

        case 'plan':
            if (e.decision === 'team_route') {
                return { ...base, kind: 'team', title: t('stepTeamRoute'), summary: queries.join(', ') || undefined, rationale: e.reason || undefined };
            }
            if (e.reason === 'supervisor.dispatch') return { ...base, kind: 'plan', title: t('stepPlanDispatch') };
            if (queries.length === 0) {
                return hasLaterPlan ? null : { ...base, kind: 'plan', title: t('stepPlanStarting'), open: true };
            }
            return {
                ...base, kind: 'plan', title: t('stepPlan'),
                summary: tn(t, 'stepPlanQueries', queries.length),
                queries, rationale: e.reason && e.reason !== 'starting' ? e.reason : undefined,
            };
        case 'iterate':
            return {
                ...base, kind: 'search', title: tf(t, 'stepRound', { n: e.step ?? 1 }), open: openRound(e),
                summary: join(findingsText(t, e), queries.length > 0 ? quoted(queries) : undefined),
                queries, files, rationale: e.reason || undefined,
            };
        case 'hop':
            if (teamTurn) {
                return { ...base, kind: 'team', title: e.query || t('stepSpecialist'), summary: typeof e.findings === 'number' ? tn(t, 'stepResults', e.findings) : undefined, files };
            }
            return {
                ...base, kind: 'search', title: tf(t, 'stepSearchN', { n: e.step ?? 1 }), open: openRound(e),
                summary: join(findingsText(t, e), queries.length > 0 ? quoted(queries) : undefined),
                queries, files,
            };
        case 'search':
            return {
                ...base, kind: 'search', title: tf(t, 'stepSearchN', { n: e.step ?? 1 }), open: openRound(e),
                summary: join(findingsText(t, e), queries.length > 0 ? quoted(queries) : undefined),
                queries, files,
            };
        case 'retrieval':
            return {
                ...base, kind: 'search', title: t('stepSearch'),
                summary: join(typeof e.findings === 'number' ? tn(t, 'stepResults', e.findings) : t('stepNoResults'), e.query ? quoted([e.query]) : undefined),
                // The decomposed sub-questions; the question itself is in the line.
                queries: e.queries?.length ? e.queries : undefined,
                files,
                lines: e.dropped ? [tn(t, 'stepRetrievalDropped', e.dropped)] : undefined,
            };
        case 'recency_listing': {
            const date = e.reason ? fmtDate(e.reason) : '';
            return {
                ...base, kind: 'listing', title: t('stepRecencyListing'),
                summary: e.findings ? tf(t, 'stepRecencySince', { n: e.findings, date }) : tf(t, 'stepRecencyNone', { date }),
            };
        }
        case 'decision':
            return decisionStep(t, e, base, queries, files, topicName);
        case 'answer':
            if (e.decision === 'team_synthesis') return { ...base, kind: 'team', title: t('stepTeamSynthesis') };
            if (e.decision === 'abstained') return { ...base, kind: 'answer', warning: true, title: t('stepAnswerAbstained') };
            return { ...base, kind: 'answer', warning: WARNING_OUTCOMES.has(e.decision ?? ''), title: t('stepAnswer'), summary: answerSummary(t, e) };
        case 'refine_start':
            return { ...base, kind: 'refine', title: t('stepRefineStart'), open: true, summary: e.claims_before ? tn(t, 'stepRefineClaims', e.claims_before) : undefined };
        case 'refine_complete': {
            if (e.reason === 'unchanged' || !e.diff || e.diff.length === 0) {
                return { ...base, kind: 'refine', title: t('stepRefineUnchanged') };
            }
            const verifierError = e.claims_after === -1;
            return {
                ...base, kind: 'refine', warning: verifierError, title: t('stepRefineDone'),
                summary: verifierError ? t('stepRefineVerifierError') : undefined,
                diff: e.diff,
                lines: !verifierError && typeof e.claims_after === 'number'
                    ? [tf(t, 'stepRefineResidual', { before: e.claims_before ?? 0, after: e.claims_after })]
                    : undefined,
            };
        }
        case 'answer_degenerate_guard':
            return {
                ...base, kind: 'answer', warning: true, title: t('stepGuard'),
                lines: typeof e.run_length === 'number' || typeof e.limit === 'number'
                    ? [tf(t, 'stepGuardDetail', { run: e.run_length ?? '–', limit: e.limit ?? '–' })]
                    : undefined,
            };
        case 'longcontext_route':
            return { ...base, kind: 'read', title: t('stepLongContext') };
        case 'longcontext_map':
            return { ...base, kind: 'read', title: tf(t, 'stepLongContextMap', { n: e.step ?? 1 }), summary: findingsText(t, e), files };
        case 'longcontext_reduce':
            return {
                ...base, kind: 'read', title: tn(t, 'stepLongContextReduce', e.findings ?? 0),
                summary: e.dropped ? tf(t, 'stepLongContextDropped', { n: e.dropped }) : undefined,
            };
        case 'primer':
            return { ...base, kind: 'read', title: t('stepPrimer'), summary: typeof e.findings === 'number' ? tn(t, 'stepResults', e.findings) : undefined };
        case 'drift_followups':
            return { ...base, kind: 'plan', title: t('stepFollowups'), summary: queries.length > 0 ? quoted(queries) : undefined, queries };
        case 'compare_section':
            return { ...base, kind: 'read', title: tf(t, 'stepCompareSection', { n: e.step ?? 1 }), summary: typeof e.findings === 'number' ? tn(t, 'stepFindings', e.findings) : undefined };
        case 'attachments':
            return {
                ...base, kind: 'attachment', warning: e.decision === 'attachments_dropped',
                title: t(e.decision === 'attachments_dropped' ? 'stepAttachmentsDropped' : 'stepAttachmentsTrimmed'),
            };
        case 'conflict_surfacing':
            if (e.reason === 'found') {
                return { ...base, kind: 'check', warning: true, title: tn(t, 'stepConflictsFound', e.findings ?? 0) };
            }
            if (e.reason === 'timeout' || e.reason === 'error') {
                return { ...base, kind: 'check', warning: true, title: t('stepConflictsIncomplete') };
            }
            return { ...base, kind: 'check', title: t('stepConflicts') };
        case 'web_search':
            return { ...base, kind: 'tool', warning: true, title: t('stepWebSearchSkipped') };
        case 'orchestrator_policy':
            return e.decision === 'fallthrough' ? { ...base, kind: 'decision', warning: true, title: t('stepPolicyFallthrough') } : null;
        case 'answer_tools_route':
            return null;
        default:
            return { ...base, kind: 'other', title: t('stepOther') };
    }
}

/** A dead end's actions (agentchat_actions.go), by id: the badge of the one the user chose. */
const INPUT_CHOICE: Record<string, string> = {
    web: 'stepInputChoseWeb', library: 'stepInputChoseLibrary', upload: 'stepInputChoseUpload', confluence: 'stepInputChoseConfluence',
};

/** A round announced at its start has no findings until its end event arrives. */
function openRound(e: TrajectoryEvent): boolean {
    return !!e.step && typeof e.findings !== 'number';
}

function decisionStep(t: T, e: TrajectoryEvent, base: Pick<Step, 'key' | 'stage' | 'warning' | 'status'>, queries: string[], files: string[], topicName?: (id: string) => string | undefined): Step | null {
    switch (e.decision) {
        case 'crag_proceed':
        case 'crag_proceed_after_rewrite':
            return null;
        case 'crag_rewrite':
            return { ...base, kind: 'search', title: t('stepRewrite') };
        case 'crag_rewrite_complete':
            return { ...base, kind: 'search', title: t('stepRewriteDone'), summary: queries.length > 0 ? quoted(queries) : undefined, queries, files };
        case 'crag_abstain':
            return {
                ...base, kind: 'decision', warning: true,
                title: t(e.reason === 'rewrite_did_not_recover' ? 'stepAbstainAfterRewrite' : 'stepAbstainNoChunks'),
            };
        case 'transform_followup':
            return { ...base, kind: 'decision', title: t('stepTransformFollowup') };
        case 'graph_traversal':
            if (!e.findings) return null;
            return { ...base, kind: 'graph', title: t('stepGraph'), summary: tn(t, 'stepGraphEntities', e.findings), queries };
        case 'budget_exceeded':
            return { ...base, kind: 'decision', warning: true, title: t('stepBudget') };
        case 'agent_tool_call': {
            // The title follows the status: set by buildSteps once the status is known.
            const bash = e.reason === BASH_TOOL ? bashRow(e.query) : undefined;
            const query = bash ? bash.text : e.query;
            return {
                ...base, kind: isSubagentTool(e.reason) ? 'subagent' : 'tool', title: '', tool: e.reason ?? '', verb: bash?.verb, toolCallId: e.tool_call_id || undefined, open: true,
                summary: join(typeof e.findings === 'number' ? tn(t, 'stepResults', e.findings) : undefined, query ? quoted([query]) : undefined,
                    e.reason === KB_SEARCH_TOOL ? searchedTopics(e.topics, topicName) : undefined),
                // A tool without search text (calculator, chunk_read) shows its arguments.
                lines: !e.query && e.args ? [e.args] : undefined,
                // An empty list is kept: a running call that clears the list (foldTodos).
                todos: e.todos,
                questions: e.questions, answers: e.answers,
            };
        }
        case 'agent_tool_call_result':
        case 'agent_tool_call_failed':
            // Folded into the call's row (buildSteps); one without a call is dropped.
            return null;
        case 'insufficient_context':
            return { ...base, kind: 'decision', warning: true, title: t('stepInsufficientContext') };
        case 'agent_input':
            // A dead end the user answered: the request, resolved into a row with its outcome.
            return {
                ...base, kind: 'decision', title: t(e.reason === 'no_files' ? 'stepInputNoFiles' : 'stepInputNoEvidence'),
                badge: e.query
                    ? { text: t(INPUT_CHOICE[e.query] ?? 'stepInputChoseOther'), tone: 'success' }
                    : { text: t('stepInputCancelled'), tone: 'neutral' },
            };
        case 'agent_dispatch':
            return { ...base, kind: 'team', title: e.reason === 'retriever' ? t('stepSpecialistRetriever') : t('stepSpecialist') };
        case 'team_route':
            return { ...base, kind: 'team', warning: true, title: t('stepTeamNoSpecialist') };
        case 'team_unavailable':
            return { ...base, kind: 'team', warning: true, title: t('stepTeamUnavailable') };
        default:
            return { ...base, kind: 'other', title: t('stepOther') };
    }
}

/** Where the thinking row goes when the trajectory has no reasoning marker
 *  (an answer stored before the marker existed): before the steps that run
 *  after the answer (fact check, guard), else last. */
function legacyThinkingIndex(trajectory: TrajectoryEvent[]): number {
    const i = trajectory.findIndex(e => POST_ANSWER_STAGES.has(e.stage));
    return i === -1 ? trajectory.length : i;
}

export interface BuildStepsOptions {
    /** The reasoning is still streaming: the last thinking row runs. */
    thinkingLive?: boolean;
    /** The turn is working now: a row whose work is not finished runs. */
    live?: boolean;
    /** The turn ended early: a row whose work is not finished ended so too. */
    ended?: 'stopped' | 'failed';
    /** Tool calls by id the user decided on: a refused one is declined. */
    approvals?: ReadonlyMap<string, { approved: boolean }>;
    /** Tool calls by id that wait for the user's decision. */
    waiting?: ReadonlySet<string>;
    /** The turn waits for a decision whose calls are not known yet: an open call waits. */
    paused?: boolean;
    /** Formats an ISO date (the recency listing's window start); default as is. */
    formatDate?: (iso: string) => string;
    /** A topic's name by id: an agent's search names the topics it searched; unknown ones are left out. */
    topicName?: (id: string) => string | undefined;
}

/** A note up to this length stands in its row in full. */
export const NOTE_CHARS = 400;

/** A trace title's length at most, in characters: a short line; the row's detail holds the whole stretch. */
const TRACE_TITLE_CHARS = 60;

/** A trace line as a row title: its first sentence, cut at a word to TRACE_TITLE_CHARS with "…". */
export function traceTitle(line: string): string {
    const sentence = /^(.{12,}?[.!?])(?=\s|$)/u.exec(line)?.[1] ?? line;
    const chars = Array.from(sentence);
    if (chars.length <= TRACE_TITLE_CHARS) return sentence;
    const cut = chars.slice(0, TRACE_TITLE_CHARS).join('');
    const space = cut.lastIndexOf(' ');
    return (space > TRACE_TITLE_CHARS / 2 ? cut.slice(0, space) : cut).replace(/[\s,;:–-]+$/u, '') + ' …';
}

/** The thinking's one line while folded: the first line, the latest while it is written. */
export function thinkingPreview(text: string, live: boolean): string {
    if (!live) return firstLine(text);
    const lines = text.split('\n').map(l => l.trim()).filter(Boolean);
    return lines.length ? firstLine(lines[lines.length - 1]) : '';
}

/**
 * The row's status, and the title that follows from it, once the whole
 * trajectory is read. `last` says the row is the last one; `lastWork` that no
 * other step but thinking follows it — an unfinished round with work after it
 * has ended (its end event can be missing: Go omits zero findings).
 */
function settle(t: T, step: Step, opts: BuildStepsOptions, lastThinking: boolean, lastWork: boolean, reasoning?: string): Step {
    const fallback: StepStatus = opts.live ? 'running' : opts.ended ?? 'done';
    if (step.thinking) {
        const live = !!opts.thinkingLive && opts.live !== false && lastThinking;
        const status: StepStatus = live ? 'running' : 'done';
        // The title is the trace's own line (its first, its latest while written), not a label
        // that says the model "thinks"; without text the row names the step: "Wird analysiert …" / "Analysiert".
        // A legacy row (no stretch text) reads the answer's reasoning.
        const trace = step.text ?? reasoning;
        const line = trace ? thinkingPreview(trace, live) : '';
        return { ...step, status, title: line ? traceTitle(line) : t(live ? 'stepThinkingLive' : 'stepThinking') };
    }
    if (step.tool !== undefined) {
        const id = step.toolCallId;
        const denied = !!id && opts.approvals?.get(id)?.approved === false;
        let status: StepStatus;
        if (denied) status = 'declined';
        else if (step.outcome) status = step.outcome;
        else if ((id && opts.waiting?.has(id)) || opts.paused) status = 'waiting';
        // A settled answer's call without a result never ran to its end (an approval that expired, say).
        else status = opts.live ? 'running' : opts.ended ?? 'stopped';
        return { ...step, status, title: toolTitle(t, step.verb ?? step.tool, status), warning: false, ...(step.tool === ASK_TOOL && askRow(t, step, status)) };
    }
    return { ...step, status: step.open && lastWork ? fallback : 'done' };
}

export function buildSteps(
    trajectory: TrajectoryEvent[] | undefined,
    reasoning: string | undefined,
    t: T,
    opts: BuildStepsOptions = {},
): Step[] {
    const { own: events, nested } = splitNested(trajectory ?? []);
    const teamTurn = events.some(e => e.stage === 'plan' && e.decision === 'team_route');
    // An agent chat answer carries each stretch of thinking as its own event
    // with its text; then the answer's reasoning is theirs joined, no row of its own.
    const ownThinking = events.some(e => e.stage === REASONING_STAGE && e.text);
    const hasReasoning = !ownThinking && !!reasoning && reasoning.trim().length > 0;
    const marker = events.findIndex(e => e.stage === REASONING_STAGE);
    const thinkingAt = hasReasoning ? (marker === -1 ? legacyThinkingIndex(events) : marker) : -1;

    const fmtDate = opts.formatDate ?? ((iso: string) => iso);
    const steps: Step[] = [];
    // Last row index per "stage:step", for the start/end merge, and the
    // (merged) event behind each row.
    const open = new Map<string, number>();
    // The row of the last tool call per tool still waiting for its result.
    const openTool = new Map<string, number>();
    const rowEvent = new Map<number, TrajectoryEvent>();
    const lastPlan = events.reduce((acc, e, i) => (e.stage === 'plan' && queriesOf(e).length > 0 ? i : acc), -1);

    // The row's detail is the thinking itself; its title is its trace line, set with its status (settle).
    const pushThinking = (key = 'thinking', text?: string) => {
        steps.push({ key, stage: REASONING_STAGE, kind: 'thinking', warning: false, thinking: true, text, title: '', status: 'done' });
    };

    events.forEach((e, i) => {
        if (i === thinkingAt) pushThinking();
        if (e.stage === REASONING_STAGE) {
            if (ownThinking && e.text) pushThinking(`thinking-${i}`, e.text);
            return;
        }
        if (e.stage === 'decision' && TOOL_RESULT.has(e.decision ?? '')) {
            // An agent chat result names its call; the others follow their tool's last call.
            const callKey = e.tool_call_id ? `id:${e.tool_call_id}` : e.reason ?? '';
            const prior = openTool.get(callKey);
            if (prior === undefined) return;
            openTool.delete(callKey);
            const merged = { ...rowEvent.get(prior)!, findings: e.findings, answers: e.answers };
            const next = stepFor(t, merged, steps[prior].key, teamTurn, false, fmtDate, opts.topicName);
            if (next) {
                steps[prior] = { ...next, open: false, outcome: e.decision === 'agent_tool_call_failed' ? 'failed' : 'done' };
                rowEvent.set(prior, merged);
            }
            return;
        }
        const mergeKey = MERGED_STAGES.has(e.stage) && e.step && !(teamTurn && e.stage === 'hop') ? `${e.stage}:${e.step}` : '';
        const prior = mergeKey ? open.get(mergeKey) : undefined;
        if (prior !== undefined) {
            const prev = steps[prior];
            // The end-of-round event carries findings and chunks; the start
            // event the queries and the rationale. Keep both.
            const merged = mergeEvents(rowEvent.get(prior)!, e);
            const next = stepFor(t, merged, prev.key, teamTurn, i < lastPlan, fmtDate, opts.topicName);
            if (next) {
                steps[prior] = next;
                rowEvent.set(prior, merged);
            }
            return;
        }
        const step = stepFor(t, e, `${i}`, teamTurn, i < lastPlan, fmtDate, opts.topicName);
        if (!step) return;
        steps.push(step);
        rowEvent.set(steps.length - 1, e);
        if (mergeKey) open.set(mergeKey, steps.length - 1);
        if (e.stage === 'decision' && e.decision === 'agent_tool_call') {
            openTool.set(e.tool_call_id ? `id:${e.tool_call_id}` : e.reason ?? '', steps.length - 1);
        }
    });
    if (thinkingAt >= events.length) pushThinking();
    // Only the last row can still be thinking: a stretch followed by a step has ended.
    const last = steps.length - 1;
    const lastWork = steps.reduce((acc, s, i) => (s.thinking ? acc : i), -1);
    const settled = steps.map((step, i) => settle(t, step, opts, i === last, i === lastWork, hasReasoning ? reasoning : undefined));
    return foldTodos(nested.size ? settled.map(step => withChildren(step, nested, t, opts)) : settled, t, !!opts.live, opts.approvals);
}

/**
 * A sub-agent's row with its own steps. They live as long as the sub-agent
 * does, so a call it left open when it ended is stopped. While it works and is
 * folded, the row's line ends with what it does now. The steps carry no call
 * id: an approval or the code of a call belongs to the answer's own calls.
 */
function withChildren(step: Step, nested: Map<string, TrajectoryEvent[]>, t: T, opts: BuildStepsOptions): Step {
    const events = step.toolCallId && step.kind === 'subagent' ? nested.get(step.toolCallId) : undefined;
    if (!events) return step;
    const live = step.status === 'running';
    const children = buildSteps(events, undefined, t, { live, ended: live ? undefined : 'stopped', formatDate: opts.formatDate })
        .map(child => ({ ...child, toolCallId: undefined }));
    return { ...step, children, summary: live ? join(step.summary, children.at(-1)?.title) : step.summary };
}

/**
 * The task list's one row: the TodoWrite calls that ran (or run) are not rows
 * of their own; the list the last of them set stands at the first one's place.
 * A call still streaming its list keeps the one before on screen, so the list
 * never blinks; a call that failed, waits or was refused keeps its own row,
 * and so does one the user approved (its row carries the approval badge).
 * An empty list (the agent cleared it) is no row.
 */
function foldTodos(steps: Step[], t: T, live: boolean, approvals?: BuildStepsOptions['approvals']): Step[] {
    const first = steps.findIndex(s => s.tool === TODO_TOOL);
    if (first === -1) return steps;
    const applied = (s: Step) => s.tool === TODO_TOOL && (s.status === 'done' || s.status === 'running');
    let todos: AgentTodo[] | undefined;
    for (const s of steps) {
        if (applied(s) && (s.status === 'done' || s.todos)) todos = s.todos;
    }
    const out = steps.filter(s => !applied(s) || (!!s.toolCallId && !!approvals?.has(s.toolCallId)));
    if (!todos?.length) return out;
    const done = todos.filter(x => x.status === 'completed').length;
    out.splice(first, 0, {
        key: TODO_ROW, stage: 'decision', kind: 'plan', warning: false, status: live ? 'running' : 'done',
        title: t('stepTodos'), summary: tf(t, 'stepTodosProgress', { done, n: todos.length }), todos,
    });
    return out;
}

function mergeEvents(a: TrajectoryEvent, b: TrajectoryEvent): TrajectoryEvent {
    return {
        ...a,
        ...Object.fromEntries(Object.entries(b).filter(([, v]) => v !== undefined && v !== '' && !(Array.isArray(v) && v.length === 0))),
        queries: b.queries?.length ? b.queries : a.queries,
        query: a.query || b.query,
        reason: a.reason || b.reason,
    };
}

/** The kinds that are work; thinking and what the agent said meanwhile are none. */
type WorkKind = Exclude<StepKind, 'thinking' | 'note'>;

// The header's phrase per kind, in the order the kinds first occur. A kind
// whose key has a `…One` form counts its steps; the others read the same for
// one step or several ("nachgedacht", "Faktencheck durchgeführt").
const SUMMARY_KEY: Record<WorkKind, { key: string; counted: boolean }> = {
    plan: { key: 'stepsSumPlan', counted: false },
    search: { key: 'stepsSumSearch', counted: true },
    decision: { key: 'stepsSumDecision', counted: true },
    answer: { key: 'stepsSumAnswer', counted: false },
    refine: { key: 'stepsSumRefine', counted: false },
    team: { key: 'stepsSumTeam', counted: false },
    tool: { key: 'stepsSumTool', counted: true },
    subagent: { key: 'stepsSumSubagent', counted: true },
    graph: { key: 'stepsSumGraph', counted: false },
    check: { key: 'stepsSumCheck', counted: false },
    read: { key: 'stepsSumRead', counted: true },
    listing: { key: 'stepsSumListing', counted: false },
    attachment: { key: 'stepsSumAttachment', counted: false },
    other: { key: 'stepsSumOther', counted: true },
};

/** At most this many phrases; past it, the last slot says how many steps are left. */
const SUMMARY_PHRASES = 3;

/**
 * The collapsed header's one line after the time: what the steps did, grouped
 * by kind in the order they happened — "Plan erstellt, 2 Suchen durchgeführt
 * und 4 weitere Schritte". Up to three phrases are named; with more kinds, two
 * are named and the rest is counted as further steps. Thinking and notes are no work
 * of their own and are left out; only those give an empty line.
 */
export function summarizeSteps(steps: Step[], t: T): string {
    const groups: { kind: WorkKind; n: number }[] = [];
    for (const s of steps) {
        // Thinking is no work of its own, and a refused or unfinished call did not run.
        // A resolved request (badge, question) is the reader's choice, not the agent's work.
        if (s.kind === 'thinking' || s.kind === 'note' || s.badge || s.tool === ASK_TOOL || s.status === 'declined' || (s.tool !== undefined && s.status === 'stopped')) continue;
        const g = groups.find(x => x.kind === s.kind);
        if (g) g.n++;
        else groups.push({ kind: s.kind, n: 1 });
    }
    const phrase = (g: { kind: WorkKind; n: number }) => {
        const { key, counted } = SUMMARY_KEY[g.kind];
        return counted ? tn(t, key, g.n) : t(key);
    };
    let parts: string[];
    if (groups.length <= SUMMARY_PHRASES) {
        parts = groups.map(phrase);
    } else {
        const named = groups.slice(0, SUMMARY_PHRASES - 1);
        const rest = groups.slice(SUMMARY_PHRASES - 1).reduce((sum, g) => sum + g.n, 0);
        parts = [...named.map(phrase), tn(t, 'stepsSumMore', rest)];
    }
    const text = parts.length > 1
        ? `${parts.slice(0, -1).join(', ')} ${t('stepsSumAnd')} ${parts[parts.length - 1]}`
        : parts[0] ?? '';
    return text.charAt(0).toUpperCase() + text.slice(1);
}

/** Fewest consecutive calls of one tool that become a group row. */
const GROUP_MIN = 2;

/**
 * A settled log's group level: consecutive finished calls of the same tool are
 * one row — "Im Web gesucht (3×)" — whose detail lists each call's line. A call
 * the reader decided on (`decided`: it carries an approval badge), a failed one
 * and anything between two calls (thinking, another step) break the run. A
 * sub-agent is never grouped: each is a task of its own, its steps are. Only
 * for a settled log: while the turn works every call is its own row, so a group
 * never forms under the reader's eyes.
 */
export function groupSteps(steps: Step[], t: T, decided: (step: Step) => boolean = () => false): Step[] {
    const out: Step[] = [];
    const groupable = (s: Step) => s.tool !== undefined && s.tool !== ASK_TOOL && s.kind !== 'subagent' && s.status === 'done' && !decided(s);
    for (let i = 0; i < steps.length;) {
        const first = steps[i];
        let end = i + 1;
        if (groupable(first)) {
            while (end < steps.length && groupable(steps[end]) && steps[end].tool === first.tool && steps[end].verb === first.verb) end++;
        }
        const run = steps.slice(i, end);
        if (run.length < GROUP_MIN) {
            out.push(first.children ? { ...first, children: groupSteps(first.children, t) } : first);
            i++;
            continue;
        }
        const queries = [...new Set(run.flatMap(s => s.queries ?? []))];
        const files = [...new Set(run.flatMap(s => s.files ?? []))];
        out.push({
            key: `group-${first.key}`, stage: first.stage, kind: first.kind, status: 'done', warning: false, tool: first.tool,
            title: tf(t, 'stepGroupCount', { title: first.title, n: run.length }),
            lines: run.map(s => s.summary || s.lines?.[0] || s.title),
            queries: queries.length ? queries : undefined, files: files.length ? files : undefined,
            group: run.length,
        });
        i = end;
    }
    return out;
}

/** Whether an answer has any step row to show. */
export function hasAgentSteps(trajectory: TrajectoryEvent[] | undefined, reasoning: string | undefined): boolean {
    return buildSteps(trajectory, reasoning, k => k).length > 0;
}
