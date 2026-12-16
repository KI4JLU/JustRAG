import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { ToolStepTracker } from '../../chatTurns/toolSteps';
import { AgentApproval } from '../chat/AgentApproval';
import { translations } from '../../i18n/translations';
import * as ThemeContext from '../../contexts/ThemeContext';
import type { AgentInterrupt } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { buildSteps, groupSteps, summarizeSteps } from './buildSteps';
import { withSubagentStep } from './subagents';
import { WorkLog } from './WorkLog';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: vi.fn() }));
const t = (key: string) => translations[key as keyof typeof translations]?.de ?? key;
beforeEach(() => {
    vi.mocked(ThemeContext.useTheme).mockReturnValue({ language: 'de', t } as unknown as ReturnType<typeof ThemeContext.useTheme>);
});

const call = (id: string, query: string): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call', reason: 'Agent', tool_call_id: id, query });
const end = (id: string, decision = 'agent_tool_call_result'): TrajectoryEvent => ({ stage: 'decision', decision, reason: 'Agent', tool_call_id: id });
// Both sub-agents use the same id for their own call.
const search = (parent: string, query: string): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'x', query, parent_call_id: parent });
const found = (parent: string): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: 'x', parent_call_id: parent });

const stored = [call('a1', 'Thema A'), call('a2', 'Thema B'), search('a2', 'beta'), search('a1', 'alpha'), found('a1'), found('a2'), end('a1'), end('a2', 'agent_tool_call_failed')];

describe('sub-agents in the work log', () => {
    it('nests parallel steps under their own call and counts them once', () => {
        const steps = groupSteps(buildSteps(stored, undefined, t), t);
        expect(steps.map(s => [s.title, s.summary, s.status])).toEqual([
            ['Teilaufgabe erledigt', '„Thema A“', 'done'], ['Teilaufgabe fehlgeschlagen', '„Thema B“', 'failed'],
        ]);
        expect(steps.map(s => s.children?.map(c => [c.title, c.summary, c.toolCallId]))).toEqual([
            [['Im Web gesucht', '„alpha“', undefined]], [['Im Web gesucht', '„beta“', undefined]],
        ]);
        expect(summarizeSteps(steps, t)).toBe('2 Teilaufgaben bearbeitet');
    });

    it('shows each sub-agent at its own state while the others work, and stops what a stop left open', () => {
        const working = stored.slice(0, 5).concat(end('a1'));
        const live = buildSteps(working, undefined, t, { live: true });
        expect(live.map(s => [s.status, s.summary])).toEqual([['done', '„Thema A“'], ['running', '„Thema B“ · Sucht im Web …']]);
        const stopped = buildSteps(working, undefined, t, { ended: 'stopped' });
        expect(stopped.map(s => s.status)).toEqual(['done', 'stopped']);
        expect(stopped[1].children?.[0].status).toBe('stopped');
    });

    it('builds the same rows live as stored, also when a replay repeats steps and the results come late', () => {
        const tracker = new ToolStepTracker();
        let steps: TrajectoryEvent[] = [];
        const wire = (id: string, type: string, data = {}) => { steps = tracker.receive({ type, toolCallId: id, ...data }, steps) ?? steps; };
        for (const [id, description] of [['a1', 'Thema A'], ['a2', 'Thema B']]) {
            wire(id, 'TOOL_CALL_START', { toolCallName: 'Agent' });
            wire(id, 'TOOL_CALL_ARGS', { delta: JSON.stringify({ description, prompt: 'p'.repeat(70_000) }) });
            wire(id, 'TOOL_CALL_END');
        }
        for (const step of [...stored.slice(2), ...stored.slice(2)]) steps = withSubagentStep(steps, step) ?? steps;
        wire('a1', 'TOOL_CALL_RESULT', { content: '{"result":"r"}' });
        wire('a2', 'TOOL_CALL_RESULT', { content: '{"error":"e"}' });
        expect(steps).toEqual(stored);
    });

    it('keeps an own call apart from a nested one with the same id', () => {
        const tracker = new ToolStepTracker();
        const steps = tracker.receive({ type: 'TOOL_CALL_START', toolCallId: 'x', toolCallName: 'web_search' }, stored);
        expect(steps).toHaveLength(stored.length + 1);
        expect(tracker.receive({ type: 'TOOL_CALL_RESULT', toolCallId: 'x', content: '{}' }, steps!)).toHaveLength(stored.length + 2);
    });

    it('folds a sub-agent\'s steps under its row', () => {
        const reasoning = () => null;
        const view = (trajectory: TrajectoryEvent[], state: 'working' | 'done') =>
            <WorkLog trajectory={trajectory} state={state} open onOpenChange={() => {}} renderReasoning={reasoning} />;
        const { rerender } = render(view(stored.slice(0, 3), 'working'));
        expect(screen.queryByTestId('nested-steps')).toBeNull();
        fireEvent.click(screen.getByRole('button', { name: /Thema B/ }));
        expect(within(screen.getByTestId('nested-steps')).getByText('„beta“')).toBeVisible();
        expect(within(screen.getByTestId('nested-steps')).getByText('Sucht im Web …')).toBeVisible();
        // A nested change alone renders the row again.
        rerender(view(stored.slice(0, 6), 'working'));
        expect(within(screen.getByTestId('nested-steps')).getByText('Im Web gesucht')).toBeVisible();
        rerender(view(stored, 'done'));
        expect(screen.queryByTestId('nested-steps')).toBeNull();
        expect(screen.getByText('2 Teilaufgaben bearbeitet')).toBeVisible();
    });
});

describe('the approval card of an Agent call', () => {
    const pause = (args: object, payload: object) => ({ id: 'i', reason: 'tool_approval', toolCallId: 'a1',
        metadata: { tool: 'Agent', request: { originalFunctionCall: { name: 'Agent', args }, toolConfirmation: { payload } } } }) as unknown as AgentInterrupt;
    const card = (p: AgentInterrupt) => render(<AgentApproval pause={p} allowChat busy={false} onChoose={() => {}} />);

    it('shows the task, the tools that would ask and the folded prompt', () => {
        card(pause({ description: 'Thema A', prompt: 'Suche alles zu A.' }, { agent: 'general-purpose', tools: ['web_search', 'mcp_lookup_0123456789abcdef0123'] }));
        expect(screen.getByText('Teilaufgabe „Thema A“ starten?')).toBeVisible();
        expect(screen.getByText(/Im Web suchen, lookup$/)).toBeVisible();
        expect(screen.queryByText('Suche alles zu A.')).toBeNull();
        fireEvent.click(screen.getByRole('button', { name: 'Auftrag anzeigen' }));
        expect(screen.getByText('Suche alles zu A.')).toBeVisible();
    });

    it('says whose agent it is when a plugin defines it', () => {
        card(pause({ description: 'Frist', prompt: 'p' }, { agent: 'study', plugin: 'Studium', tools: [] }));
        expect(screen.getByText(/Unteragent: study \(Studium\)/)).toBeVisible();
    });

    it('can be decided without the arguments a reader may not see', () => {
        card(pause({}, {}));
        expect(screen.getByText('Teilaufgabe starten?')).toBeVisible();
        expect(screen.getByRole('button', { name: 'Einmal erlauben' })).toBeEnabled();
    });
});
