import { describe, it, expect, vi, beforeEach } from 'vitest';
import { useState } from 'react';
import { render, screen, fireEvent, within } from '@testing-library/react';
import { parseTodoArgs, TODO_ROW } from './todos';
import { buildSteps, summarizeSteps } from './buildSteps';
import { WorkLog, type WorkLogProps } from './WorkLog';
import { logOpenByDefault } from './workState';
import { ToolStepTracker } from '../../chatTurns/toolSteps';
import { translations } from '../../i18n/translations';
import * as ThemeContext from '../../contexts/ThemeContext';
import type { AgentTodo, TrajectoryEvent } from '../../types';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: vi.fn() }));

const t = (k: string) => translations[k as keyof typeof translations]?.de ?? k;

const plan: AgentTodo[] = [
    { content: 'Quellen suchen', activeForm: 'Sucht Quellen', status: 'completed' },
    { content: 'Bericht schreiben', activeForm: 'Schreibt den Bericht', status: 'in_progress' },
    { content: 'Prüfen', activeForm: 'Prüft', status: 'pending' },
];
const call = (id: string, todos?: AgentTodo[]): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call', reason: 'TodoWrite', tool_call_id: id, todos });
const result = (id: string, failed = false): TrajectoryEvent => ({ stage: 'decision', decision: failed ? 'agent_tool_call_failed' : 'agent_tool_call_result', reason: 'TodoWrite', tool_call_id: id });
const search = (id: string): TrajectoryEvent[] => [
    { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: id, query: 'Frist' },
    { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: id },
];

// Oracle: the server's rules (parseAgentTodos in agentchat_todo.go), case by case.
describe('parseTodoArgs', () => {
    it.each([
        ['a list', JSON.stringify({ todos: plan }), plan],
        ['a cleared list', '{"todos":[]}', []],
        ['no list', '{}', undefined],
        ['not JSON', '{"todos":', undefined],
        ['a wrong status', '{"todos":[{"content":"a","activeForm":"b","status":"done"}]}', undefined],
        ['a blank content', '{"todos":[{"content":" ","activeForm":"b","status":"pending"}]}', undefined],
        ['a U+0085-only content (blank in Go)', '{"todos":[{"content":"\\u0085","activeForm":"b","status":"pending"}]}', undefined],
        ['a U+FEFF-only content (not blank in Go)', '{"todos":[{"content":"\\ufeff","activeForm":"b","status":"pending"}]}', [{ content: '\ufeff', activeForm: 'b', status: 'pending' }]],
        ['no activeForm', '{"todos":[{"content":"a","status":"pending"}]}', undefined],
        ['300 characters', JSON.stringify({ todos: [{ content: 'ä'.repeat(300), activeForm: 'b', status: 'pending' }] }), [{ content: 'ä'.repeat(300), activeForm: 'b', status: 'pending' }]],
        ['301 characters', JSON.stringify({ todos: [{ content: 'ä'.repeat(301), activeForm: 'b', status: 'pending' }] }), undefined],
        ['51 tasks', JSON.stringify({ todos: Array.from({ length: 51 }, () => plan[2]) }), undefined],
    ])('reads %s', (_, raw, want) => {
        expect(parseTodoArgs(raw)).toEqual(want);
    });
});

// Oracle: the stored step (answerSteps): the call carries its list, no argument preview.
describe('ToolStepTracker with TodoWrite', () => {
    it('puts the list on the call once its arguments are complete', () => {
        const tracker = new ToolStepTracker();
        let steps: TrajectoryEvent[] = [];
        const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
        const raw = JSON.stringify({ todos: plan });
        apply({ type: 'TOOL_CALL_START', toolCallId: 't1', toolCallName: 'TodoWrite' });
        apply({ type: 'TOOL_CALL_ARGS', toolCallId: 't1', delta: raw.slice(0, 20) });
        expect(steps).toEqual([call('t1')]);
        apply({ type: 'TOOL_CALL_ARGS', toolCallId: 't1', delta: raw.slice(20) });
        apply({ type: 'TOOL_CALL_END', toolCallId: 't1' });
        apply({ type: 'TOOL_CALL_RESULT', toolCallId: 't1', content: '{}' });
        apply({ type: 'TOOL_CALL_START', toolCallId: 't2', toolCallName: 'TodoWrite' });
        apply({ type: 'TOOL_CALL_ARGS', toolCallId: 't2', delta: '{"todos":[{"content":"a"}]}' });
        apply({ type: 'TOOL_CALL_END', toolCallId: 't2' });
        apply({ type: 'TOOL_CALL_START', toolCallId: 't3', toolCallName: 'TodoWrite' });
        apply({ type: 'TOOL_CALL_ARGS', toolCallId: 't3', delta: '{"todos":[]}' });
        apply({ type: 'TOOL_CALL_END', toolCallId: 't3' });
        expect(steps).toEqual([call('t1', plan), result('t1'), call('t2'), call('t3', [])]);
    });

    it('keeps the longest list the server accepts', () => {
        const tracker = new ToolStepTracker();
        let steps: TrajectoryEvent[] = [];
        const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
        const long = Array.from({ length: 50 }, () => ({ content: '漢'.repeat(300), activeForm: '字'.repeat(300), status: 'pending' as const }));
        const raw = JSON.stringify({ todos: long });
        expect(new TextEncoder().encode(raw).length).toBeGreaterThan(64 * 1024);
        apply({ type: 'TOOL_CALL_START', toolCallId: 't1', toolCallName: 'TodoWrite' });
        for (let i = 0; i < raw.length; i += 4096) apply({ type: 'TOOL_CALL_ARGS', toolCallId: 't1', delta: raw.slice(i, i + 4096) });
        apply({ type: 'TOOL_CALL_END', toolCallId: 't1' });
        expect(steps[0].todos).toEqual(long);
    });
});

describe('buildSteps with a task list', () => {
    it('folds the calls into one row at the first call, holding the last list', () => {
        const done = plan.map(x => ({ ...x, status: 'completed' as const }));
        const steps = buildSteps([call('t1', plan), result('t1'), ...search('w1'), call('t2', done), result('t2')], undefined, t);
        expect(steps.map(s => s.key)).toEqual([TODO_ROW, '2']);
        expect(steps[0]).toMatchObject({ title: 'Aufgabenliste', summary: '3 von 3 erledigt', status: 'done', kind: 'plan', todos: done });
        expect(summarizeSteps(steps, t)).toBe('Plan erstellt und 1 Werkzeug genutzt');
    });

    it('keeps the list on screen while the next update streams, and a failed update as its own row', () => {
        const live = buildSteps([call('t1', plan), result('t1'), call('t2')], undefined, t, { live: true });
        expect(live.map(s => [s.key, s.status])).toEqual([[TODO_ROW, 'running']]);
        expect(live[0].todos).toBe(plan);
        const failed = buildSteps([call('t1', plan), result('t1'), call('t2'), result('t2', true)], undefined, t);
        expect(failed.map(s => [s.key, s.title])).toEqual([[TODO_ROW, 'Aufgabenliste'], ['2', 'Aufgabenliste fehlgeschlagen']]);
    });

    it('keeps an approved update as its own row, with its approval', () => {
        const steps = buildSteps([call('t1', plan), result('t1')], undefined, t, { approvals: new Map([['t1', { approved: true }]]) });
        expect(steps.map(s => [s.key, s.toolCallId, s.title])).toEqual([[TODO_ROW, undefined, 'Aufgabenliste'], ['0', 't1', 'Aufgabenliste aktualisiert']]);
    });

    it('clears the list as soon as a complete empty update streams', () => {
        expect(buildSteps([call('t1', plan), result('t1'), call('t2', [])], undefined, t, { live: true })).toEqual([]);
    });

    it('shows no row for a list the agent cleared', () => {
        expect(buildSteps([call('t1', plan), result('t1'), call('t2'), result('t2')], undefined, t)).toEqual([]);
    });
});

function Harness({ state, ...props }: Omit<WorkLogProps, 'open' | 'onOpenChange' | 'renderReasoning'>) {
    const [open, setOpen] = useState<boolean | null>(null);
    return <WorkLog {...props} state={state} open={open ?? logOpenByDefault(state, false)} onOpenChange={setOpen} renderReasoning={() => null} />;
}

describe('WorkLog with a task list', () => {
    beforeEach(() => {
        vi.mocked(ThemeContext.useTheme).mockReturnValue({ language: 'de', t } as unknown as ReturnType<typeof ThemeContext.useTheme>);
    });
    const trajectory = [call('t1', plan), result('t1'), ...search('w1')];

    it('shows the list under the header while working, the task in progress as the live line', () => {
        render(<Harness state="working" trajectory={trajectory} />);
        const list = screen.getByRole('list', { name: 'Aufgabenliste' });
        expect(within(list).getAllByRole('listitem').map(li => [li.textContent, li.getAttribute('data-todo-status')])).toEqual([
            ['Quellen suchen', 'completed'], ['Schreibt den Bericht', 'in_progress'], ['Prüfen', 'pending'],
        ]);
        // Not among the rows: the list stands once.
        expect(screen.getAllByRole('list', { name: 'Aufgabenliste' })).toHaveLength(1);
        expect(screen.getByTestId('work-log').querySelectorAll('[data-stage]')).toHaveLength(1);
    });

    it('offers no empty fold while the list is the only step', () => {
        render(<Harness state="working" trajectory={[call('t1', plan), result('t1')]} />);
        expect(screen.getByRole('list', { name: 'Aufgabenliste' })).toBeInTheDocument();
        expect(screen.queryByRole('button')).toBeNull();
    });

    it('stays under the header when the log folds while the answer streams', () => {
        render(<WorkLog state="working" trajectory={trajectory} open={false} onOpenChange={() => {}} renderReasoning={() => null} />);
        expect(screen.getByRole('list', { name: 'Aufgabenliste' })).toBeInTheDocument();
    });

    it('settled, folds the list into a row of the log', () => {
        render(<Harness state="done" trajectory={[...trajectory, { stage: 'agent_worked', duration_ms: 9_000 }]} />);
        expect(screen.queryByRole('list', { name: 'Aufgabenliste' })).toBeNull();
        fireEvent.click(screen.getByTestId('work-log-header'));
        const row = screen.getByText('Aufgabenliste').closest('[data-stage]') as HTMLElement;
        expect(within(row).getByText('1 von 3 erledigt')).toBeInTheDocument();
        expect(screen.queryByRole('list', { name: 'Aufgabenliste' })).toBeNull();
        fireEvent.click(within(row).getByText('Aufgabenliste'));
        const items = within(screen.getByRole('list', { name: 'Aufgabenliste' })).getAllByRole('listitem');
        // Settled, the task in progress names its task: nothing runs any more.
        expect(items.map(li => li.textContent)).toEqual(['Quellen suchen', 'Bericht schreiben', 'Prüfen']);
    });
});
