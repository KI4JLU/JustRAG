import { describe, it, expect, vi, beforeEach } from 'vitest';
import { useState } from 'react';
import { act, render, screen, fireEvent, within } from '@testing-library/react';
import { WorkLog, type WorkLogProps } from './WorkLog';
import { buildSteps, summarizeSteps } from './buildSteps';
import { WorkStartContext } from './workTime';
import { PendingStepContext, StepApprovalsContext } from './approvals';
import { WorkCompactingContext, logOpenByDefault } from './workState';
import { ToolCodeContext } from './toolCodeContext';
import { translations } from '../../i18n/translations';
import * as ThemeContext from '../../contexts/ThemeContext';
import type { TrajectoryEvent } from '../../types';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: vi.fn() }));

function useLang(language: 'de' | 'en') {
    vi.mocked(ThemeContext.useTheme).mockReturnValue({
        language,
        t: (k: string) => translations[k as keyof typeof translations]?.[language] ?? k,
    } as unknown as ReturnType<typeof ThemeContext.useTheme>);
}

/** The caller owns the open state and applies the folding rule, as MessageContent does. */
function Harness({ state = 'done', answerStarted = false, ...props }: Omit<WorkLogProps, 'open' | 'onOpenChange' | 'renderReasoning' | 'state'>
    & { state?: WorkLogProps['state']; answerStarted?: boolean; reasoningText?: string }) {
    const [open, setOpen] = useState<boolean | null>(null);
    return <WorkLog {...props} state={state} open={open ?? logOpenByDefault(state, answerStarted)} onOpenChange={setOpen}
        renderReasoning={text => <p>{props.reasoningText ?? text ?? props.reasoning}</p>} />;
}

const rows = () => [...screen.getByTestId('work-log').querySelectorAll('[data-stage]')];
const rowOf = (text: string) => screen.getByText(text).closest('[data-stage]') as HTMLElement;

const planExecute: TrajectoryEvent[] = [
    { stage: 'plan', reason: 'starting' },
    { stage: 'plan', queries: ['Anmeldefrist Bachelorarbeit', 'Verlängerung'], reason: 'Frist und Ausnahme getrennt suchen' },
    { stage: 'iterate', step: 1, queries: ['Anmeldefrist Bachelorarbeit'] },
    { stage: 'iterate', step: 1, query: 'Anmeldefrist Bachelorarbeit', findings: 3, chunks: [{ idx: 1, file_name: 'PO Informatik 2024.pdf', score: 0.9 }] },
    { stage: 'reasoning', text: 'Ich prüfe die PO.' },
    { stage: 'answer', step: 1, decision: 'answered_after_iter' },
    { stage: 'agent_worked', duration_ms: 14_000 },
];

describe('WorkLog', () => {
    beforeEach(() => useLang('de'));

    it('renders nothing for a settled answer without steps or time', () => {
        const { container } = render(<Harness trajectory={[{ stage: 'decision', decision: 'crag_proceed' }]} />);
        expect(container).toBeEmptyDOMElement();
    });

    it('heads a settled answer with the time first, then what the steps did, folded', () => {
        render(<Harness trajectory={planExecute} />);
        const header = screen.getByRole('button', { name: '14 Sek. gearbeitet · Plan erstellt, 1 Suche durchgeführt und Recherche abgeschlossen' });
        expect(header).toHaveAttribute('aria-expanded', 'false');
        expect(screen.queryByText('Recherche-Runde 1')).toBeNull();
        fireEvent.click(header);
        expect(rows().map(r => r.getAttribute('data-stage'))).toEqual(['plan', 'iterate', 'reasoning', 'answer']);
        // One chevron, after the line; the header controls the list.
        expect(header.querySelectorAll('svg')).toHaveLength(1);
        expect(header).toHaveAttribute('aria-controls', screen.getByText('Recherche-Runde 1').closest('[id]')?.id);
    });

    it('folds each row\'s detail under its line; the thinking row is titled with its trace', () => {
        render(<Harness trajectory={planExecute} reasoningText="REASONING BODY" />);
        fireEvent.click(screen.getByRole('button', { name: /^14 Sek\. gearbeitet/ }));
        expect(screen.queryByText('PO Informatik 2024.pdf')).toBeNull();
        expect(rowOf('Ich prüfe die PO.')).toHaveAttribute('data-stage', 'reasoning');
        // A system mark, not a brain.
        expect(rowOf('Ich prüfe die PO.').querySelector('svg.lucide-cpu')).not.toBeNull();
        expect(screen.queryByText('REASONING BODY')).toBeNull();
        fireEvent.click(within(rowOf('Recherche-Runde 1')).getByRole('button'));
        expect(screen.getByText('PO Informatik 2024.pdf')).toBeVisible();
        const thinking = rowOf('Ich prüfe die PO.');
        fireEvent.click(within(thinking).getByRole('button'));
        expect(screen.getByText('REASONING BODY')).toBeVisible();
        // Open, the title names the step; the trace is below it, not repeated above.
        expect(within(thinking).getByRole('button')).toHaveTextContent(/^Analysiert$/);
        // A row without detail is no toggle.
        expect(within(rowOf('Recherche abgeschlossen')).queryByRole('button')).toBeNull();
    });

    it('while working: counts up, stays open, shows the running row live with its detail open', () => {
        useLang('en');
        const steps: TrajectoryEvent[] = [{ stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'Weather Giessen', tool_call_id: 'c1' }];
        render(<WorkStartContext.Provider value={Date.now() - 12_000}><Harness state="working" trajectory={steps} /></WorkStartContext.Provider>);
        const header = screen.getByRole('button', { name: /^Working for 1[23]s$/ });
        expect(header).toHaveAttribute('aria-expanded', 'true');
        const row = rowOf('Searching the web …');
        expect(row).toHaveAttribute('data-step-status', 'running');
        expect(row.closest('[data-status]')).toHaveAttribute('data-status', 'active');
    });

    it('only the header while working without a step: no toggle, no second indicator', () => {
        render(<WorkStartContext.Provider value={Date.now()}><Harness state="working" trajectory={[]} /></WorkStartContext.Provider>);
        expect(screen.getByTestId('work-log-header')).toHaveTextContent('Arbeitet seit 1 Sek.');
        expect(screen.queryByRole('button')).toBeNull();
    });

    it('a working log without a start from its chat counts from its first render', () => {
        vi.useFakeTimers();
        try {
            render(<Harness state="working" trajectory={[]} />);
            act(() => { vi.advanceTimersByTime(5_000); });
            expect(screen.getByTestId('work-log-header')).toHaveTextContent('Arbeitet seit 5 Sek.');
        } finally {
            vi.useRealTimers();
        }
    });

    it('folds under the header once the answer text starts; the reader can fold it before', () => {
        const { rerender } = render(<Harness state="working" trajectory={planExecute.slice(0, 4)} />);
        expect(screen.getByRole('button', { name: /^Arbeitet seit/ })).toHaveAttribute('aria-expanded', 'true');
        rerender(<Harness state="working" answerStarted trajectory={planExecute.slice(0, 4)} />);
        expect(screen.getByRole('button', { name: /^Arbeitet seit/ })).toHaveAttribute('aria-expanded', 'false');
    });

    it('says stopped and failed in the header; the unfinished call is stopped', () => {
        const steps: TrajectoryEvent[] = [
            { stage: 'decision', decision: 'agent_tool_call', reason: 'code_exec', tool_call_id: 'c1' },
            { stage: 'agent_worked', duration_ms: 9_000 },
        ];
        render(<Harness state="stopped" trajectory={steps} />);
        fireEvent.click(screen.getByRole('button', { name: /^Nach 9 Sek\. gestoppt/ }));
        expect(rowOf('Code-Ausführung abgebrochen')).toHaveAttribute('data-step-status', 'stopped');
    });

    it('a queued answer says so in its header, as a status', () => {
        render(<Harness state="queued" trajectory={[]} />);
        expect(screen.getByRole('status')).toHaveTextContent(translations.chatTurnQueued.de);
    });

    it('a decided call keeps its badge; a refused one is declined, a failed one failed', () => {
        const approvals = new Map([
            ['c1', { runId: 'r', toolCallId: 'c1', tool: 'web_search', approved: true, scope: 'once' as const, automatic: false }],
            ['c2', { runId: 'r', toolCallId: 'c2', tool: 'web_fetch', approved: false, scope: 'once' as const, automatic: false }],
        ]);
        render(<StepApprovalsContext.Provider value={approvals}><Harness trajectory={[
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'Wetter Gießen', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_fetch', query: 'https://go.dev', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'web_fetch', tool_call_id: 'c2' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'calculator', args: '{}', tool_call_id: 'c3' },
            { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'calculator', tool_call_id: 'c3' },
            { stage: 'agent_worked', duration_ms: 6_000 },
        ]} /></StepApprovalsContext.Provider>);
        fireEvent.click(screen.getByRole('button', { name: /^6 Sek\. gearbeitet/ }));
        const search = rowOf('Im Web gesucht');
        expect(within(search).getByText('Einmal erlaubt')).toBeVisible();
        expect(within(search).getByText('„Wetter Gießen“')).toBeVisible();
        const fetch = rowOf('Abruf der Webseite abgelehnt');
        // The title says it was refused; no second "Abgelehnt" badge.
        expect(within(fetch).queryByText('Abgelehnt')).not.toBeInTheDocument();
        expect(fetch).toHaveAttribute('data-step-status', 'declined');
        expect(rowOf('Berechnung fehlgeschlagen')).toHaveAttribute('data-step-status', 'failed');
        expect(fetch.querySelector('svg')).not.toHaveClass('text-warning');
    });

    it('a degrading step gets the warning icon, a routine one not', () => {
        render(<Harness trajectory={[
            { stage: 'decision', decision: 'crag_rewrite' },
            { stage: 'decision', decision: 'crag_abstain', reason: 'no_relevant_chunks' },
        ]} />);
        fireEvent.click(screen.getByRole('button', { name: '1 Suche durchgeführt und 1 Entscheidung getroffen' }));
        const [rewrite, abstain] = screen.getByTestId('work-log').querySelectorAll('[data-stage="decision"]');
        expect(rewrite.querySelector('svg')).not.toHaveClass('text-warning');
        expect(abstain.querySelector('svg')).toHaveClass('text-warning');
    });

    it('rows on screen at the first render do not animate; a row that arrives later does', () => {
        const first = planExecute.slice(0, 4);
        const { rerender } = render(<Harness state="working" trajectory={first} />);
        expect(rowOf('Recherche-Runde 1').closest('[data-slot=chain-of-thought-step]')).not.toHaveClass('animate-in');
        rerender(<Harness state="working" trajectory={[...first, { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', query: 'Frist' }]} />);
        expect(rowOf('Sucht in den Quellen …').closest('[data-slot=chain-of-thought-step]')).toHaveClass('animate-in');
        expect(rowOf('Recherche-Runde 1').closest('[data-slot=chain-of-thought-step]')).not.toHaveClass('animate-in');
        // Folded and opened again, the row shows without a second fade.
        const header = screen.getByTestId('work-log-header');
        fireEvent.click(header);
        fireEvent.click(header);
        expect(rowOf('Sucht in den Quellen …').closest('[data-slot=chain-of-thought-step]')).not.toHaveClass('animate-in');
    });
});

// The request lifecycle: pending → card outside the fold, the call waits;
// decided → no card, the call is a row with its badge.
describe('WorkLog request lifecycle', () => {
    beforeEach(() => useLang('de'));
    const steps: TrajectoryEvent[] = [
        { stage: 'reasoning', text: 'Ich suche.' },
        { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'Wetter', tool_call_id: 'c1' },
    ];
    const pending = (ids: string[]) => ({ card: <div data-testid="decision">Im Web suchen?</div>, toolCallIds: new Set(ids) });

    it('waits: the header says so, the call waits, the card stands below the rows outside the fold', () => {
        render(<PendingStepContext.Provider value={pending(['c1'])}><Harness state="waiting" trajectory={steps} /></PendingStepContext.Provider>);
        const header = screen.getByRole('button', { name: 'Wartet auf deine Entscheidung' });
        expect(header).toHaveAttribute('aria-expanded', 'true');
        expect(rowOf('Websuche wartet auf Freigabe')).toHaveAttribute('data-step-status', 'waiting');
        const card = screen.getByTestId('decision');
        expect(rowOf('Websuche wartet auf Freigabe').contains(card)).toBe(false);
        // Folding the log keeps the request on screen.
        fireEvent.click(header);
        expect(screen.queryByText('Websuche wartet auf Freigabe')).toBeNull();
        expect(screen.getByTestId('decision')).toBeVisible();
    });

    it('shows the card under the header when there is no step yet', () => {
        render(<PendingStepContext.Provider value={pending([])}><Harness state="waiting" trajectory={[]} /></PendingStepContext.Provider>);
        expect(screen.getByTestId('decision')).toBeVisible();
    });

    it('resolved: the card is gone and the call is a row with its badge, running again as the turn resumes', () => {
        const approvals = new Map([['c1', { runId: 'r', toolCallId: 'c1', tool: 'web_search', approved: true, scope: 'chat' as const, automatic: false }]]);
        render(<StepApprovalsContext.Provider value={approvals}><Harness state="working" trajectory={steps} /></StepApprovalsContext.Provider>);
        expect(screen.queryByTestId('decision')).toBeNull();
        const row = rowOf('Sucht im Web …');
        expect(row).toHaveAttribute('data-step-status', 'running');
        expect(within(row).getByText('In diesem Chat erlaubt')).toBeVisible();
    });
});

describe('WorkLog while the chat summarises its history', () => {
    beforeEach(() => useLang('de'));
    // Oracle: the header names the compaction after the time while the turn works, and not once it settled.
    it('says so in the header after the time', () => {
        const { rerender } = render(<WorkCompactingContext.Provider value><Harness state="working" trajectory={[]} /></WorkCompactingContext.Provider>);
        expect(screen.getByTestId('work-log-header')).toHaveTextContent(/^Arbeitet seit \d+ Sek\. · Fasst den Verlauf zusammen …$/);
        rerender(<WorkCompactingContext.Provider value><Harness state="done" trajectory={[{ stage: 'agent_worked', duration_ms: 4000 }]} /></WorkCompactingContext.Provider>);
        expect(screen.getByTestId('work-log-header')).not.toHaveTextContent('Verlauf');
    });
});

describe('WorkLog group level', () => {
    beforeEach(() => useLang('de'));
    const calls: TrajectoryEvent[] = ['Mensa', 'Bibliothek'].flatMap((query, i) => [
        { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query, tool_call_id: `c${i}` },
        { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: `c${i}` },
    ]);
    // Oracle: groupSteps applies to a settled log only; a working log shows every call.
    it('groups consecutive calls once settled, never while working', () => {
        const { rerender } = render(<Harness state="working" trajectory={calls} />);
        expect(rows()).toHaveLength(2);
        rerender(<Harness state="done" trajectory={calls} />);
        fireEvent.click(screen.getByTestId('work-log-header'));
        expect(rows()).toHaveLength(1);
        expect(screen.getByText('Im Web gesucht (2×)')).toBeInTheDocument();
    });
});

describe('WorkLog tool icons', () => {
    beforeEach(() => useLang('de'));
    // Oracle: code runs in a terminal; other tools keep the wrench.
    it('marks a code run with the terminal icon', () => {
        render(<Harness state="working" trajectory={[
            { stage: 'decision', decision: 'agent_tool_call', reason: 'code_exec', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'Wetter', tool_call_id: 'c2' },
        ]} />);
        const [code, search] = rows();
        expect(code.querySelector('svg.lucide-terminal')).not.toBeNull();
        expect(search.querySelector('svg.lucide-wrench')).not.toBeNull();
    });
});

describe('WorkLog code steps', () => {
    beforeEach(() => useLang('de'));
    const ran: TrajectoryEvent[] = [
        { stage: 'decision', decision: 'agent_tool_call', reason: 'code_exec', tool_call_id: 'c1' },
        { stage: 'decision', decision: 'agent_tool_call_result', reason: 'code_exec', tool_call_id: 'c1' },
    ];
    // Oracle: the step list carries no code; an opened code step loads it once by its call id.
    it('shows the code a finished call ran when the step is opened', async () => {
        const load = vi.fn(() => Promise.resolve({ tool: 'code_exec', code: 'print(6 * 7)' }));
        render(<ToolCodeContext.Provider value={load}><Harness trajectory={ran} /></ToolCodeContext.Provider>);
        fireEvent.click(screen.getByTestId('work-log-header'));
        expect(load).not.toHaveBeenCalled();
        fireEvent.click(within(rowOf('Code ausgeführt')).getByRole('button'));
        expect(await screen.findByText('print(6 * 7)', { exact: false })).toBeVisible();
        expect(load).toHaveBeenCalledWith('c1');
    });

    it('is no toggle where no code can be loaded', () => {
        render(<Harness trajectory={ran} />);
        fireEvent.click(screen.getByTestId('work-log-header'));
        expect(within(rowOf('Code ausgeführt')).queryByRole('button')).toBeNull();
    });

    it('shows what the agent said between its steps: short in full, long folded, never in the summary', () => {
        const long = `Erste Zeile der Erklärung.\n\n${'Wort '.repeat(120)}`;
        render(<Harness state="working" trajectory={[
            { stage: 'agent_note', text: 'Ich suche zuerst in der PO.', tool_call_id: 'c1' },
            { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', query: 'PO', tool_call_id: 'c1' },
            { stage: 'agent_note', text: long, tool_call_id: 'c2' },
        ]} />);
        expect(rows().map(r => r.getAttribute('data-stage'))).toEqual(['agent_note', 'decision', 'agent_note']);
        expect(within(rowOf('Ich suche zuerst in der PO.')).queryByRole('button')).toBeNull();
        fireEvent.click(screen.getByRole('button', { name: /^Erste Zeile/ }));
        expect(screen.getByText(/Wort Wort/)).toBeInTheDocument();
        expect(summarizeSteps(buildSteps([{ stage: 'agent_note', text: 'Hallo' }], undefined, k => k), k => k)).toBe('');
    });
});
