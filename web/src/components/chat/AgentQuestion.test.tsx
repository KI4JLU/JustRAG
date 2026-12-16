import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { readFileSync } from 'node:fs';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AgentInterruptCard } from './AgentInterruptCard';
import type { AgentInterrupt } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { translations } from '../../i18n/translations';

const de = (key: string) => translations[key as keyof typeof translations]?.de ?? key;
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: de, language: 'de' }) }));
const toastError = vi.fn();
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: toastError }) }));
const resume = vi.fn<(...args: unknown[]) => Promise<void>>(() => Promise.resolve());
vi.mock('../../chatTurns/context', () => ({
    useChatTurns: () => ({ resume, open: vi.fn(), updateAgentActivity: vi.fn(),
        chatAnswers: () => new Map([['turn', { questionId: 'q', runId: 'run' }]]) }),
}));

// The card as the server sends it (TestQuestionSurfaceGolden): a single choice with a preview, and a multiple choice.
const surface: unknown = JSON.parse(readFileSync('../go-backend/internal/chat/testdata/a2ui/question_surface.json', 'utf8'));
const ask = (id: string, operations: unknown = surface): AgentInterrupt =>
    ({ id, reason: 'user_question', message: '', toolCallId: `c-${id}`, metadata: { tool: 'AskUserQuestion', a2ui_operations: operations } });
const search: AgentInterrupt = { id: 's', reason: 'tool_approval', message: '', toolCallId: 'c-s',
    metadata: { tool: 'web_search', allowChat: true, request: { originalFunctionCall: { name: 'web_search', args: { query: 'x' } } } } };
const asked: TrajectoryEvent[] = [{ stage: 'decision', decision: 'agent_tool_call', reason: 'AskUserQuestion', tool_call_id: 'c-a', questions: ['Welcher Zeitraum?', 'Welche Themen?'] }];
const show = (...interrupts: AgentInterrupt[]) => render(<AgentInterruptCard chatId="chat" turnId="turn" agentId="atlas" interrupts={interrupts}
    steps={asked} chatDisabled={false} onChatDisabled={vi.fn()} selectQuestion={vi.fn()} />);
const sent = () => resume.mock.calls[0][3];
const steps = () => resume.mock.calls[0][7];
const send = () => screen.getByRole('button', { name: 'Antworten' });

const choose = async () => {
    fireEvent.click(await screen.findByRole('radio', { name: /Alle/ }));
    fireEvent.click(screen.getByRole('checkbox', { name: /Chemie/ }));
    await waitFor(() => expect(send()).toBeEnabled());
};
const action = (name: string, context: unknown) =>
    ({ version: '1.0', action: expect.objectContaining({ name, surfaceId: 'a', context }) });
const result = (answers?: Record<string, string>) =>
    ({ stage: 'decision', decision: 'agent_tool_call_result', reason: 'AskUserQuestion', tool_call_id: 'c-a', ...(answers && { answers }) });

// Oracle: what the server reads (bindQuestionAnswers in agentchat_question.go): the surface's own action, with one answer per question in order.
describe('AgentQuestion', () => {
    beforeEach(() => { resume.mockClear(); resume.mockResolvedValue(undefined); toastError.mockClear(); });

    it('answers every question with the surface’s own action', async () => {
        show(ask('a'));
        const period = await screen.findByRole('radiogroup', { name: 'Welcher Zeitraum?' });
        expect(send()).toBeDisabled();
        fireEvent.click(within(period).getByRole('radio', { name: '2025 (Empfohlen) – Nur neue Quellen' }));
        const topics = screen.getByRole('group', { name: 'Welche Themen?' });
        fireEvent.click(within(topics).getByRole('checkbox', { name: /Chemie/ }));
        fireEvent.click(within(topics).getByRole('checkbox', { name: 'Physik' }));
        fireEvent.change(screen.getByRole('textbox', { name: 'Eigene Antwort: Welche Themen?' }), { target: { value: ' Biologie ' } });
        await waitFor(() => expect(send()).toBeEnabled());
        fireEvent.click(send());
        await waitFor(() => expect(resume).toHaveBeenCalled());
        expect(sent()).toEqual([{ interruptId: 'a', status: 'resolved', payload: action('answer', { answers: [
            { selected: ['2025 (Empfohlen)'], other: '' }, { selected: ['Physik', 'Chemie'], other: ' Biologie ' }] }) }]);
        // The row of the log has the answer at once, as the stored answer will.
        expect(steps()).toEqual([...asked, result({ 'Welcher Zeitraum?': '2025 (Empfohlen)', 'Welche Themen?': 'Physik, Chemie, Biologie' })]);
        expect(resume.mock.calls[0][6], 'an answer is no approval').toEqual([]);
    });

    it('takes an own answer alone, but no blanks', async () => {
        show(ask('a'));
        fireEvent.click(await screen.findByRole('checkbox', { name: 'Physik' }));
        const field = screen.getByRole('textbox', { name: 'Eigene Antwort: Welcher Zeitraum?' });
        fireEvent.change(field, { target: { value: '  ' } });
        expect(send()).toBeDisabled();
        fireEvent.change(field, { target: { value: 'seit 1607' } });
        await waitFor(() => expect(send()).toBeEnabled());
        // As checkAnswers counts: characters, not UTF-16 units.
        for (const [value, ok] of [['🎉'.repeat(1000), true], ['x'.repeat(1001), false], ['a\u0000', false], ['\u0085', false], ['x', true]] as const) {
            fireEvent.change(field, { target: { value } });
            await waitFor(() => expect(send().hasAttribute('disabled'), JSON.stringify(value.slice(0, 5))).toBe(!ok));
        }
        fireEvent.change(field, { target: { value: 'x'.repeat(1001) } });
        expect(await screen.findByText('Höchstens 1.000 Zeichen.')).toBeVisible();
    });

    it('can only skip a card it cannot show, beside an approval', async () => {
        vi.spyOn(console, 'warn').mockImplementationOnce(() => {});
        show(ask('a', [{ version: '1.0' }]), search);
        expect(await screen.findByText('Die Frage des Agenten lässt sich nicht anzeigen')).toBeVisible();
        fireEvent.click(screen.getByRole('button', { name: 'Überspringen' }));
        expect(resume).not.toHaveBeenCalled();
        fireEvent.click(screen.getByRole('button', { name: de('agentAllowOnce') }));
        expect(sent()).toContainEqual({ interruptId: 'a', status: 'cancelled' });
    });

    it('never allows a second skill script with the first', () => {
        const script = (id: string): AgentInterrupt => ({ id, reason: 'tool_approval', message: '', toolCallId: `c-${id}`,
            metadata: { tool: 'run_skill_script', allowChat: true, request: { originalFunctionCall: { name: 'run_skill_script', args: { path: `${id}.py` } } } } });
        show(script('one'), script('two'));
        fireEvent.click(screen.getAllByRole('button', { name: de('agentAllowChat') })[0]);
        expect(resume, 'the other script still waits for its own decision').not.toHaveBeenCalled();
    });

    it('shows a preview as plain text', async () => {
        const { container } = show(ask('a'));
        expect(await screen.findByText('<b>1607</b> bis heute')).toBeVisible();
        expect(container.querySelector('b')).toBeNull();
    });

    it('skips without an answer', async () => {
        show(ask('a'));
        fireEvent.click(await screen.findByRole('button', { name: 'Überspringen' }));
        await waitFor(() => expect(resume).toHaveBeenCalled());
        expect(sent()).toEqual([{ interruptId: 'a', status: 'resolved', payload: action('skip', {}) }]);
        expect(steps()).toEqual([...asked, result()]);
    });

    it('waits for an approval in the same pause; the reply can be changed until then', async () => {
        show(ask('a'), search);
        await choose();
        fireEvent.click(send());
        expect(await screen.findByText('Beantwortet')).toBeVisible();
        expect(resume).not.toHaveBeenCalled();
        fireEvent.click(screen.getByRole('button', { name: de('agentApprovalChange') }));
        expect(screen.getByRole('radio', { name: /Alle/ })).toBeChecked();
        fireEvent.click(send());
        await screen.findByText('Beantwortet');
        fireEvent.click(screen.getByRole('button', { name: de('agentAllowOnce') }));
        expect(sent()).toEqual([
            { interruptId: 'a', status: 'resolved', payload: action('answer', { answers: [{ selected: ['Alle'], other: '' }, { selected: ['Chemie'], other: '' }] }) },
            { interruptId: 's', status: 'resolved', payload: { approved: true, scope: 'once' } }]);
    });

    it('keeps the draft when sending fails', async () => {
        resume.mockRejectedValue(new Error('offline'));
        show(ask('a'));
        await choose();
        fireEvent.click(send());
        await waitFor(() => expect(toastError).toHaveBeenCalled());
        expect(await screen.findByRole('radio', { name: /Alle/ })).toBeChecked();
        await waitFor(() => expect(send()).toBeEnabled());
        await new Promise(r => setTimeout(r, 5)); // another timestamp
        fireEvent.click(send());
        await waitFor(() => expect(resume).toHaveBeenCalledTimes(2));
        expect(resume.mock.calls[1][2], 'the same answer is the same request').toBe(resume.mock.calls[0][2]);
    });
});
