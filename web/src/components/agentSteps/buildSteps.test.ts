import { describe, it, expect } from 'vitest';
import { TOOL_VERBS, buildSteps, firstLine, groupSteps, traceTitle, hasAgentSteps, summarizeSteps, thinkingPreview, toolNoun, toolTitle } from './buildSteps';
import { translations } from '../../i18n/translations';
import type { TrajectoryEvent } from '../../types';

const de = (k: string) => translations[k as keyof typeof translations]?.de ?? k;
const en = (k: string) => translations[k as keyof typeof translations]?.en ?? k;

// Every code the backend emits (go-backend/internal/chat: emitTrajectory call
// sites). Oracle for "no internal id reaches the reader": no rendered title
// or summary contains one of these strings.
const ALL_EVENTS: TrajectoryEvent[] = [
    { stage: 'orchestrator_policy', decision: 'fallthrough', reason: 'forced orchestrator plan_execute could not run' },
    { stage: 'plan', reason: 'starting' },
    { stage: 'plan', queries: ['Frist', 'Antrag'], reason: 'Zwei Aspekte' },
    { stage: 'iterate', step: 1, queries: ['Frist'], reason: 'erste Runde' },
    { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', findings: 3 },
    { stage: 'iterate', step: 1, query: 'Frist', findings: 2, chunks: [{ idx: 1, file_name: 'po.pdf', score: 0.9 }] },
    { stage: 'decision', step: 2, decision: 'budget_exceeded', reason: 'tokens' },
    { stage: 'decision', decision: 'crag_rewrite', reason: 'low_relevance_retrying' },
    { stage: 'decision', decision: 'crag_rewrite_complete', query: 'Frist Antrag' },
    { stage: 'decision', decision: 'crag_abstain', reason: 'rewrite_did_not_recover' },
    { stage: 'decision', decision: 'crag_abstain', reason: 'no_relevant_chunks' },
    { stage: 'decision', decision: 'transform_followup', reason: 'reformat previous answer; retrieval skipped' },
    { stage: 'decision', decision: 'graph_traversal', reason: 'fired', queries: ['JLU'], findings: 1 },
    { stage: 'decision', decision: 'agent_dispatch', reason: 'retriever' },
    { stage: 'decision', decision: 'team_unavailable', reason: 'team not found' },
    { stage: 'decision', decision: 'team_route', reason: 'no specialist selected: x' },
    { stage: 'decision', decision: 'agent_input', reason: 'no_evidence', query: 'web' },
    { stage: 'longcontext_route', mode: 'map_reduce', query: 'q' },
    { stage: 'longcontext_map', step: 1, findings: 4 },
    { stage: 'longcontext_reduce', findings: 9, dropped: 2 },
    { stage: 'primer', findings: 3 },
    { stage: 'drift_followups', queries: ['a', 'b'] },
    { stage: 'search', step: 1, query: 'a', findings: 0 },
    { stage: 'compare_section', step: 1, findings: 2 },
    { stage: 'attachments', decision: 'attachments_dropped', reason: 'context budget: …' },
    { stage: 'attachments', decision: 'attachments_kb_trimmed', reason: 'attached documents first: …' },
    { stage: 'conflict_surfacing', reason: 'found', findings: 2 },
    { stage: 'conflict_surfacing', reason: 'timeout' },
    { stage: 'web_search', decision: 'skipped', reason: 'Web search is not available' },
    { stage: 'answer', step: 2, decision: 'answered_after_iter' },
    { stage: 'answer', decision: 'answered_after_plan' },
    { stage: 'refine_start', mode: 'surgical', claims_before: 2 },
    { stage: 'refine_complete', mode: 'surgical', claims_before: 2, claims_after: 0, diff: [{ kind: 'added', text: 'neu ' }] },
    { stage: 'answer_degenerate_guard', decision: 'truncated', limit: 400, run_length: 1234 },
    { stage: 'recency_listing', findings: 3, reason: '2026-10-29' },
    { stage: 'retrieval', step: 1, query: 'Frist', queries: ['Frist', 'Antrag'], findings: 8, chunks: [{ idx: 1, file_name: 'po.pdf', score: 0.9 }] },
    { stage: 'retrieval', step: 1, decision: 'context_reduced', dropped: 3 },
    { stage: 'decision', decision: 'insufficient_context' },
    { stage: 'decision', decision: 'agent_tool_call', reason: 'keyword_search', query: 'Frist', args: '{"query":"Frist"}' },
    { stage: 'decision', decision: 'agent_tool_call_result', reason: 'keyword_search', findings: 2 },
    { stage: 'decision', decision: 'agent_tool_call', reason: 'calculator', args: '{"expression":"2*3"}' },
    { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'calculator' },
];

const INTERNAL_IDS = [
    'orchestrator_policy', 'fallthrough', 'plan_execute', 'starting', 'agent_tool_call', 'kb_search', 'budget_exceeded',
    'crag_', 'rewrite_did_not_recover', 'no_relevant_chunks', 'transform_followup', 'graph_traversal', 'agent_dispatch',
    'retriever', 'team_unavailable', 'team_route', 'longcontext', 'map_reduce', 'drift', 'compare_section', 'attachments_',
    'conflict_surfacing', 'timeout', 'web_search', 'skipped', 'answered_after', 'refine_', 'surgical',
    'answer_degenerate_guard', 'truncated', 'relevant_chunks_sufficient', 'retrieval', 'context_reduced',
    'insufficient_context', 'recency_listing', 'agent_tool_call_result', 'agent_tool_call_failed', 'keyword_search', 'calculator',
];

describe('buildSteps', () => {
    it('labels every backend code; no internal id reaches the reader (de and en)', () => {
        for (const t of [de, en]) {
            const steps = buildSteps(ALL_EVENTS, undefined, t);
            const text = steps.map(s => `${s.title} ${s.summary ?? ''}`).join('\n');
            for (const id of INTERNAL_IDS) expect(text, id).not.toContain(id);
            expect(steps.some(s => s.title === t('stepOther'))).toBe(false);
        }
    });

    it('drops housekeeping: CRAG proceed, policy match, tool route, empty graph lookup', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'crag_proceed', reason: 'relevant_chunks_sufficient' },
            { stage: 'decision', decision: 'crag_proceed_after_rewrite' },
            { stage: 'orchestrator_policy', decision: 'plan_execute', mode: 'force', policy_rule: 0 },
            { stage: 'answer_tools_route', decision: 'lookup', findings: 2 },
            { stage: 'decision', decision: 'graph_traversal', reason: 'skipped_no_entity' },
        ], undefined, de);
        expect(steps).toEqual([]);
        expect(hasAgentSteps([{ stage: 'decision', decision: 'crag_proceed' }], undefined)).toBe(false);
    });

    it('merges a round announced at its start and reported at its end into one row', () => {
        const steps = buildSteps([
            { stage: 'iterate', step: 1, queries: ['Frist', 'Antrag'], reason: 'erste Runde' },
            { stage: 'iterate', step: 1, query: 'Frist', findings: 3, chunks: [{ idx: 1, file_name: 'po.pdf', score: 1 }, { idx: 2, file_name: 'po.pdf', score: 1 }] },
            { stage: 'iterate', step: 2, queries: ['Gebühr'] },
        ], undefined, de);
        expect(steps).toHaveLength(2);
        expect(steps[0]).toMatchObject({
            title: 'Recherche-Runde 1', queries: ['Frist', 'Antrag'], files: ['po.pdf'], rationale: 'erste Runde',
            summary: '+3 neue Treffer · „Frist“ · „Antrag“',
        });
        expect(steps[1].title).toBe('Recherche-Runde 2');
    });

    it('keeps the planner placeholder only until the plan arrives', () => {
        expect(buildSteps([{ stage: 'plan', reason: 'starting' }], undefined, de).map(s => s.title)).toEqual(['Plan wird erstellt']);
        expect(buildSteps([
            { stage: 'plan', reason: 'starting' },
            { stage: 'plan', queries: ['a', 'b', 'c'] },
        ], undefined, de).map(s => `${s.title}: ${s.summary}`)).toEqual(['Plan: 3 Teilfragen']);
    });

    it('places the thinking at the reasoning marker', () => {
        const steps = buildSteps([
            { stage: 'plan', queries: ['a'] },
            { stage: 'reasoning' },
            { stage: 'answer' },
            { stage: 'refine_start', claims_before: 1 },
        ], '## Überlegung\nDie PO regelt das.', de);
        expect(steps.map(s => s.kind)).toEqual(['plan', 'thinking', 'answer', 'refine']);
        // The thinking is the row's detail, so the row repeats none of it.
        // Its title is the trace's first line, not a label.
        expect(steps[1]).toMatchObject({ title: 'Überlegung', thinking: true });
        expect(steps[1].summary).toBeUndefined();
    });

    it('gives an agent answer one thinking row per stretch of thinking, each with its text', () => {
        const trajectory = [
            { stage: 'reasoning', text: 'Ich suche.' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'Wetter', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: 'c1' },
            { stage: 'reasoning', text: 'Ich fasse zusammen.' },
        ];
        // The answer's reasoning is the stretches joined: no row of its own.
        const steps = buildSteps(trajectory, 'Ich suche.Ich fasse zusammen.', de, { thinkingLive: true });
        expect(steps.map(s => [s.kind, s.title, s.text ?? ''])).toEqual([
            ['thinking', 'Ich suche.', 'Ich suche.'],
            ['tool', 'Im Web gesucht', ''],
            ['thinking', 'Ich fasse zusammen.', 'Ich fasse zusammen.'],
        ]);
        // Only the last stretch can still be thinking.
        expect(buildSteps(trajectory.slice(0, 2), 'Ich suche.', de, { thinkingLive: true })[0].status).toBe('done');
    });

    it('without a marker (older answers) puts the thinking before the post-answer steps, else last', () => {
        expect(buildSteps([{ stage: 'answer' }, { stage: 'refine_start' }], 'x', de).map(s => s.kind)).toEqual(['answer', 'thinking', 'refine']);
        expect(buildSteps([{ stage: 'plan', queries: ['a'] }], 'x', de).map(s => s.kind)).toEqual(['plan', 'thinking']);
        expect(buildSteps(undefined, 'nur Denken', de).map(s => s.kind)).toEqual(['thinking']);
    });

    it('ignores the marker when there is no reasoning text', () => {
        expect(buildSteps([{ stage: 'reasoning' }], undefined, de)).toEqual([]);
        expect(buildSteps([{ stage: 'reasoning' }], '   ', de)).toEqual([]);
    });

    it('says the thinking is live while it streams; without a readable line it names the step', () => {
        expect(buildSteps(undefined, 'x', de, { thinkingLive: true })[0]).toMatchObject({ title: 'x', status: 'running' });
        expect(buildSteps(undefined, '**', de, { thinkingLive: true })[0].title).toBe('Wird analysiert …');
        expect(buildSteps(undefined, '**', de)[0].title).toBe('Analysiert');
    });

    it('marks degrading outcomes as warnings, a routine decision not', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'crag_rewrite' },
            { stage: 'decision', decision: 'crag_abstain', reason: 'no_relevant_chunks' },
            { stage: 'answer', decision: 'abstained' },
            { stage: 'answer_degenerate_guard', limit: 400, run_length: 1234 },
        ], undefined, de);
        expect(steps.map(s => s.warning)).toEqual([false, true, true, true]);
        expect(steps[3].lines).toEqual(['Wiederholung: 1234 Zeichen · Grenze: 400']);
    });

    it('shows a team turn as router, specialists and synthesis', () => {
        const steps = buildSteps([
            { stage: 'plan', decision: 'team_route', reason: 'beide relevant', queries: ['Netz', 'Recht'] },
            { stage: 'hop', step: 1, query: 'Netz', findings: 4, reason: 'specialist_complete' },
            { stage: 'hop', step: 2, query: 'Recht', findings: 2, reason: 'specialist_complete' },
            { stage: 'answer', decision: 'team_synthesis', step: 2 },
        ], undefined, en);
        expect(steps.map(s => `${s.title}|${s.summary ?? ''}`)).toEqual([
            'Team router|Netz, Recht', 'Netz|4 results', 'Recht|2 results', 'Combined the specialists\' answers|',
        ]);
        expect(steps[0].rationale).toBe('beide relevant');
    });

    it('counts in the singular for one', () => {
        const steps = buildSteps([
            { stage: 'plan', queries: ['a'] },
            { stage: 'iterate', step: 1, findings: 1 },
            { stage: 'refine_start', claims_before: 1 },
            { stage: 'conflict_surfacing', reason: 'found', findings: 1 },
        ], undefined, de);
        expect(steps.map(s => s.summary ?? s.title)).toEqual(['1 Teilfrage', '+1 neuer Treffer', '1 Aussage betroffen', '1 Widerspruch zwischen Quellen']);
    });

    it('renders an unknown stage as a generic step', () => {
        expect(buildSteps([{ stage: 'brand_new_stage' }], undefined, de)[0]).toMatchObject({ title: 'Zwischenschritt', kind: 'other' });
    });
});

describe('buildSteps: the standard path and answer-time tools', () => {
    it('shows the search with its hits, query and files; the dropped passages join its row', () => {
        const steps = buildSteps([
            { stage: 'retrieval', step: 1, query: 'Frist', findings: 8, chunks: [{ idx: 1, file_name: 'po.pdf', score: 1 }] },
            { stage: 'decision', decision: 'crag_proceed' },
            { stage: 'retrieval', step: 1, decision: 'context_reduced', dropped: 3 },
        ], undefined, de);
        expect(steps).toHaveLength(1);
        expect(steps[0]).toMatchObject({
            kind: 'search', title: 'Suche', summary: '8 Treffer · „Frist“', files: ['po.pdf'],
            lines: ['3 weniger belastbare Stellen aussortiert'], warning: false,
        });
        expect(steps[0].queries).toBeUndefined();
    });

    it('lists the decomposed sub-questions and says when nothing was found', () => {
        const [step] = buildSteps([{ stage: 'retrieval', step: 1, query: 'Frist und Gebühr', queries: ['Frist', 'Gebühr'] }], undefined, en);
        expect(step).toMatchObject({ summary: 'no results · „Frist und Gebühr“', queries: ['Frist', 'Gebühr'] });
    });

    it('marks the sufficient-context refusal as a warning', () => {
        expect(buildSteps([{ stage: 'decision', decision: 'insufficient_context' }], undefined, de)[0])
            .toMatchObject({ kind: 'decision', warning: true, title: 'Quellen reichen für eine belastbare Antwort nicht aus' });
    });

    it('formats the recency window with the given formatter', () => {
        const fmt = (iso: string) => iso.split('-').reverse().join('.');
        expect(buildSteps([{ stage: 'recency_listing', findings: 4, reason: '2026-10-29' }], undefined, de, { formatDate: fmt })[0])
            .toMatchObject({ kind: 'listing', title: 'Neueste Dokumente aufgelistet', summary: '4 seit 29.10.2026' });
        expect(buildSteps([{ stage: 'recency_listing', reason: '2026-10-29' }], undefined, de, { formatDate: fmt })[0].summary)
            .toBe('keine seit 29.10.2026');
    });

    it('folds a tool result into its call; a failure warns; arguments show when there is no query', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'Frist' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'calculator', args: '{"expression":"2*3"}' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'kb_search', findings: 4 },
            { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'calculator' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', findings: 1 },
        ], undefined, de);
        // The title follows the status (verb table); a failure is a status, not the warning triangle.
        expect(steps.map(s => `${s.title}|${s.summary ?? ''}|${s.warning}|${s.status}`)).toEqual([
            'In den Quellen gesucht|4 Treffer · „Frist“|false|done',
            'Berechnung fehlgeschlagen||false|failed',
        ]);
        expect(steps[1].lines).toEqual(['{"expression":"2*3"}']);
    });

    it('an agent chat result folds into its call by id; plugin tools are named', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'a', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'b', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'web_search', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_fetch', query: 'https://go.dev', tool_call_id: 'c3' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'delegate_rechner_12345678901234567890', tool_call_id: 'c4' },
        ], undefined, de);
        // A settled answer's call without a result never ran to its end (an expired approval, say).
        expect(steps.map(s => `${s.title}|${s.toolCallId}|${s.status}`)).toEqual([
            'Websuche fehlgeschlagen|c1|failed',
            'Websuche abgebrochen|c2|stopped',
            'Abruf der Webseite abgebrochen|c3|stopped',
            'Unteragent rechner abgebrochen|c4|stopped',
        ]);
    });

    // Oracle: the stored step names topic ids (TestAnswerStepBuilderSearchTopics); the row
    // names those the reader knows, in their order, and a grouped run keeps each call's line.
    it('an agent search names the topics it searched; a topic chat search names none', () => {
        const names = new Map([['t1', '123'], ['t2', 'Excel']]);
        const events: TrajectoryEvent[] = [
            { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'KI-Strategie', tool_call_id: 'c1', topics: ['t1', 'gone'] },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'KI-Strategie', tool_call_id: 'c2', topics: ['t2'] },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'Frist', tool_call_id: 'c3' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'kb_search', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'kb_search', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'kb_search', tool_call_id: 'c3' },
        ];
        const steps = buildSteps(events, undefined, de, { topicName: id => names.get(id) });
        expect(steps.map(s => s.summary)).toEqual(['„KI-Strategie“ · 123', '„KI-Strategie“ · Excel', '„Frist“']);
        expect(groupSteps(steps, de)[0].lines).toEqual(['„KI-Strategie“ · 123', '„KI-Strategie“ · Excel', '„Frist“']);
        // Without names (outside an agent chat) the row shows the query only.
        expect(buildSteps(events, undefined, de).map(s => s.summary)).toEqual(['„KI-Strategie“', '„KI-Strategie“', '„Frist“']);
    });

    it('a live tool call shows before its result arrives', () => {
        expect(buildSteps([{ stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'JLU Mensa' }], undefined, de)[0])
            .toMatchObject({ kind: 'tool', title: 'Websuche abgebrochen', summary: '„JLU Mensa“', status: 'stopped' });
        expect(buildSteps([{ stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'JLU Mensa' }], undefined, de, { live: true })[0])
            .toMatchObject({ title: 'Sucht im Web …', status: 'running' });
    });
});

describe('summarizeSteps', () => {
    const sum = (events: TrajectoryEvent[], reasoning: string | undefined, t: (k: string) => string) =>
        summarizeSteps(buildSteps(events, reasoning, t), t);

    it('names up to three kinds in the order they happened, counting where it reads naturally', () => {
        expect(sum([{ stage: 'plan', queries: ['a'] }], undefined, de)).toBe('Plan erstellt');
        expect(sum([{ stage: 'iterate', step: 1 }, { stage: 'iterate', step: 2 }, { stage: 'answer' }], undefined, de))
            .toBe('2 Suchen durchgeführt und Recherche abgeschlossen');
        // Thinking is no work of its own: left out.
        expect(sum([{ stage: 'plan', queries: ['a'] }, { stage: 'reasoning' }, { stage: 'answer' }], 'x', en))
            .toBe('Made a plan and finished the research');
    });

    it('past three kinds names two and counts the remaining steps', () => {
        const events: TrajectoryEvent[] = [
            { stage: 'plan', queries: ['a', 'b'] },
            { stage: 'iterate', step: 1 }, { stage: 'iterate', step: 2 },
            { stage: 'reasoning' }, { stage: 'answer' },
            { stage: 'refine_start', claims_before: 1 }, { stage: 'refine_complete', diff: [{ kind: 'added', text: 'x' }] },
        ];
        expect(sum(events, 'x', de)).toBe('Plan erstellt, 2 Suchen durchgeführt und 3 weitere Schritte');
        expect(sum(events, 'x', en)).toBe('Made a plan, ran 2 searches and 3 more steps');
        expect(sum([{ stage: 'plan', queries: ['a'] }, { stage: 'iterate', step: 1 }, { stage: 'reasoning' }, { stage: 'answer' }, { stage: 'refine_start' }], 'x', de))
            .toBe('Plan erstellt, 1 Suche durchgeführt und 2 weitere Schritte');
    });

    it('capitalises a lower-case first phrase and counts one in the singular', () => {
        expect(sum(undefined as unknown as TrajectoryEvent[], 'x', de)).toBe('');
        expect(sum([{ stage: 'iterate', step: 1 }, { stage: 'plan', queries: ['a'] }, { stage: 'answer' }, { stage: 'refine_start' }], undefined, de))
            .toBe('1 Suche durchgeführt, Plan erstellt und 2 weitere Schritte');
    });

    it('does not count a refused call as a tool used', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'x', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_fetch', query: 'y', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_fetch', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'code_exec', tool_call_id: 'c3' },
        ], undefined, de, { approvals: new Map([['c1', { approved: false }]]) });
        // Refused (c1) and never finished (c3, an expired approval) are not counted.
        expect(summarizeSteps(steps, de)).toBe('1 Werkzeug genutzt');
    });

    it('every kind has a phrase in both languages', () => {
        for (const t of [de, en]) {
            const text = sum(ALL_EVENTS, 'x', t);
            expect(text).not.toMatch(/stepsSum/);
        }
        for (const k of ['Plan', 'Search', 'SearchOne', 'Decision', 'DecisionOne', 'Answer', 'Refine', 'Team', 'Tool', 'ToolOne',
            'Graph', 'Check', 'Read', 'ReadOne', 'Listing', 'Attachment', 'Other', 'OtherOne', 'More', 'MoreOne', 'And']) {
            expect(de(`stepsSum${k}`), k).not.toBe(`stepsSum${k}`);
            expect(en(`stepsSum${k}`), k).not.toBe(`stepsSum${k}`);
        }
    });
});

describe('firstLine', () => {
    it('takes the first non-empty line without markdown markers', () => {
        expect(firstLine('\n\n**Ich** prüfe `die` PO.\nZweite Zeile')).toBe('Ich prüfe die PO.');
        expect(firstLine('- Punkt eins')).toBe('Punkt eins');
        expect(firstLine('1. Schritt')).toBe('Schritt');
    });
});

describe('a skill the agent loaded', () => {
    it('is one step named after the skill, before the thinking row', () => {
        const steps = buildSteps([{ stage: 'agent_skill_load', step: 1, query: 'brainstorming' }], 'Überlegung', de);
        expect(steps.map(step => [step.kind, step.title, step.summary])).toEqual([
            ['tool', 'Skill geladen', 'brainstorming'],
            ['thinking', steps[1].title, steps[1].summary],
        ]);
    });
});

describe('the time an agent worked', () => {
    it('is not a row of its own', () => {
        expect(buildSteps([{ stage: 'agent_worked', duration_ms: 29_000 }], undefined, de)).toEqual([]);
    });
});

// Oracle: the lifecycle contract in buildSteps (StepStatus) and the verb
// table — tense follows the status, one table per tool.
describe('buildSteps: step status and verbs', () => {
    const call = (id: string, tool = 'web_search'): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call', reason: tool, query: 'Wetter', tool_call_id: id });
    const result = (id: string, tool = 'web_search', failed = false): TrajectoryEvent =>
        ({ stage: 'decision', decision: failed ? 'agent_tool_call_failed' : 'agent_tool_call_result', reason: tool, tool_call_id: id });
    const row = (events: TrajectoryEvent[], opts = {}) => buildSteps(events, undefined, de, opts).map(s => `${s.title}|${s.status}`);

    it('a call runs while the turn works, is done with its result, fails with a failed one', () => {
        expect(row([call('c1')], { live: true })).toEqual(['Sucht im Web …|running']);
        expect(row([call('c1'), result('c1')], { live: true })).toEqual(['Im Web gesucht|done']);
        expect(row([call('c1'), result('c1', 'web_search', true)], { live: true })).toEqual(['Websuche fehlgeschlagen|failed']);
    });

    it('a call that waits for a decision waits; a refused one is declined, result or not', () => {
        expect(row([call('c1')], { waiting: new Set(['c1']) })).toEqual(['Websuche wartet auf Freigabe|waiting']);
        // A paused turn whose decision is still loading: its open call waits, it is not stopped.
        expect(row([call('c1')], { paused: true })).toEqual(['Websuche wartet auf Freigabe|waiting']);
        const denied = new Map([['c1', { approved: false }]]);
        expect(row([call('c1')], { approvals: denied, live: true })).toEqual(['Websuche abgelehnt|declined']);
        expect(row([call('c1'), result('c1', 'web_search', true)], { approvals: denied })).toEqual(['Websuche abgelehnt|declined']);
        // An allowed call follows its result.
        expect(row([call('c1'), result('c1')], { approvals: new Map([['c1', { approved: true }]]) })).toEqual(['Im Web gesucht|done']);
    });

    it('a call the turn ended before is stopped (or failed with the turn); finished ones keep theirs', () => {
        expect(row([call('c1'), result('c1'), call('c2', 'code_exec')], { ended: 'stopped' }))
            .toEqual(['Im Web gesucht|done', 'Code-Ausführung abgebrochen|stopped']);
        expect(row([call('c2', 'code_exec')], { ended: 'failed' })).toEqual(['Code-Ausführung fehlgeschlagen|failed']);
    });

    it('every tool in the table has all three forms in both languages, and plugin tools take their name', () => {
        for (const [tool, forms] of Object.entries(TOOL_VERBS)) {
            for (const t of [de, en]) {
                for (const key of [forms.running, forms.done, forms.noun]) expect(t(key), `${tool}:${key}`).not.toBe(key);
            }
        }
        expect(toolTitle(de, 'mcp_kalender_12345678901234567890', 'running')).toBe('Nutzt Konnektor kalender …');
        expect(toolTitle(en, 'delegate_rechner_12345678901234567890', 'declined')).toBe('Subagent rechner denied');
        expect(toolTitle(de, 'unbekannt', 'done')).toBe('Werkzeug genutzt');
        expect(toolNoun(de, 'web_fetch')).toBe('Abruf der Webseite');
        expect(toolTitle(de, 'Read', 'running')).toBe('Liest eine Datei …');
        expect(toolTitle(de, 'Read', 'done')).toBe('Datei gelesen');
        expect(toolTitle(de, 'Glob', 'done')).toBe('Dateien gesucht');
        expect(toolTitle(de, 'Grep', 'done')).toBe('Dateien durchsucht');
        expect(toolTitle(en, 'Grep', 'failed')).toBe('Searching the files failed');
        expect(toolTitle(de, 'Write', 'done')).toBe('Datei geschrieben');
        expect(toolTitle(de, 'Edit', 'done')).toBe('Datei bearbeitet');
        expect(toolNoun(de, 'unbekannt')).toBe('unbekannt');
    });

    it('a round announced at its start runs until its end event, then is one done row', () => {
        const start: TrajectoryEvent = { stage: 'iterate', step: 1, queries: ['Frist'] };
        expect(row([start], { live: true })).toEqual(['Recherche-Runde 1|running']);
        expect(row([start, { stage: 'iterate', step: 1, findings: 2 }], { live: true })).toEqual(['Recherche-Runde 1|done']);
        expect(row([start], { ended: 'stopped' })).toEqual(['Recherche-Runde 1|stopped']);
        // A round whose end event never came (zero findings are omitted) has ended once later work started.
        expect(row([start, { stage: 'iterate', step: 2, queries: ['Frist'] }], { live: true }))
            .toEqual(['Recherche-Runde 1|done', 'Recherche-Runde 2|running']);
        // A fact check runs until it is complete.
        expect(row([{ stage: 'refine_start' }], { live: true })).toEqual(['Faktencheck: Antwort wird korrigiert|running']);
    });

    it('the thinking row runs only as the last row while live, titled with its latest line, then its first', () => {
        const events: TrajectoryEvent[] = [{ stage: 'reasoning', text: '## Plan\nErst suchen.\nDann **antworten**.' }];
        const [live] = buildSteps(events, undefined, de, { thinkingLive: true, live: true });
        expect([live.title, live.status]).toEqual(['Dann antworten.', 'running']);
        const [done] = buildSteps(events, undefined, de);
        expect([done.title, done.status]).toEqual(['Plan', 'done']);
        // A long line is cut to a title; the row truncates it further to its width.
        const [long] = buildSteps([{ stage: 'reasoning', text: 'ä'.repeat(200) }], undefined, de);
        expect(long.title).toBe('ä'.repeat(60) + ' …');
        expect(thinkingPreview('', true)).toBe('');
    });
});

describe('a dead end the user answered', () => {
    it('is a decision row with the chosen action as its badge, and no work in the summary', () => {
        const steps = buildSteps([
            { stage: 'decision', decision: 'agent_input', reason: 'no_evidence', query: 'web' },
            { stage: 'decision', decision: 'agent_input', reason: 'no_files' },
            { stage: 'decision', decision: 'agent_input', reason: 'no_evidence', query: 'something_new' },
        ], undefined, de);
        expect(steps.map(s => [s.title, s.badge?.text, s.badge?.tone, s.status])).toEqual([
            [de('stepInputNoEvidence'), de('stepInputChoseWeb'), 'success', 'done'],
            [de('stepInputNoFiles'), de('stepInputCancelled'), 'neutral', 'done'],
            [de('stepInputNoEvidence'), de('stepInputChoseOther'), 'success', 'done'],
        ]);
        expect(summarizeSteps(steps, de)).toBe('');
    });
});

describe('groupSteps', () => {
    const call = (id: string, tool: string, query: string): TrajectoryEvent[] => [
        { stage: 'decision', decision: 'agent_tool_call', reason: tool, query, tool_call_id: id },
        { stage: 'decision', decision: 'agent_tool_call_result', reason: tool, tool_call_id: id },
    ];
    // Oracle: runs of finished calls of one tool, unbroken by any other row and by a decided call.
    it('makes one row of consecutive finished calls of one tool, each call a line of its detail', () => {
        const steps = buildSteps([
            ...call('a', 'web_search', 'Mensa'), ...call('b', 'web_search', 'Bibliothek'), ...call('c', 'web_search', 'Sport'),
            { stage: 'reasoning', text: 'Jetzt lesen.' },
            ...call('d', 'web_fetch', 'https://a.example'),
            ...call('e', 'kb_search', 'Frist'), ...call('f', 'kb_search', 'Antrag'),
            { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'Prüfung', tool_call_id: 'g' },
            { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'kb_search', tool_call_id: 'g' },
        ], undefined, de);
        const grouped = groupSteps(steps, de, s => s.toolCallId === 'f');
        expect(grouped.map(s => [s.title, s.group])).toEqual([
            [`${de('verbWebSearchDone')} (3×)`, 3],
            ['Jetzt lesen.', undefined],
            [de('verbWebFetchDone'), undefined],
            [de('verbKbSearchDone'), undefined],
            [de('verbKbSearchDone'), undefined],
            [toolTitle(de, 'kb_search', 'failed'), undefined],
        ]);
        expect(grouped[0].lines).toEqual(['„Mensa“', '„Bibliothek“', '„Sport“']);
        expect(grouped[0].key).toBe(`group-${steps[0].key}`);
        // The header counts every call (WorkLog summarises the ungrouped steps).
        expect(summarizeSteps(steps, de)).toBe(de('stepsSumTool').replace('{n}', '7').replace(/^./, c => c.toUpperCase()));
    });
});

// Oracle: a short line for the row; the whole stretch stays in the row's detail.
describe('traceTitle', () => {
    it('keeps the first sentence and cuts a long one at a word', () => {
        expect(traceTitle('Fulda done. Now Limburg.')).toBe('Fulda done. Now Limburg.');
        expect(traceTitle('All three searches are complete. Next, write a report of 300+ words.'))
            .toBe('All three searches are complete.');
        expect(traceTitle('The user is asking a question in German: "Wie wird das Wetter heute in Gießen?" (What is the weather)'))
            .toBe('The user is asking a question in German: "Wie wird das …');
        expect(traceTitle('Summary in German: Cloudy, overcast, high of about 10°C, low of 6°C, dry, wind from the southwest'))
            .toBe('Summary in German: Cloudy, overcast, high of about 10°C …');
    });
});
