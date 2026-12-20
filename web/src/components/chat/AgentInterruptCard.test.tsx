import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AgentInterruptCard } from './AgentInterruptCard';
import { usePauseDecisions } from './usePauseDecisions';
import type { AgentInterrupt } from '../../chatTurns/agent';
import { translations } from '../../i18n/translations';

const en = (key: string) => translations[key as keyof typeof translations]?.en ?? key;
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: en, language: 'en' }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));
const resume = vi.fn(() => Promise.resolve());
const pending = { value: false };
vi.mock('../../chatTurns/context', () => ({
    useChatTurns: () => ({ resume, open: vi.fn(), updateAgentActivity: vi.fn(),
        subscribeAnswers: () => () => {}, resumePending: () => pending.value, resumed: () => new Promise(() => {}),
        chatAnswers: () => new Map([['turn', { questionId: 'q', runId: 'run' }]]) }),
}));

const search = (id: string, query: string): AgentInterrupt => ({ id, reason: 'tool_approval', message: '', toolCallId: `c-${id}`,
    metadata: { tool: 'web_search', allowChat: true, request: { originalFunctionCall: { name: 'web_search', args: { query } } } } });
const interrupts = [search('i1', 'Gießen'), search('i2', 'Frankfurt')];
function Card({ items }: { items: AgentInterrupt[] }) {
    const pause = usePauseDecisions({ chatId: 'chat', turnId: 'turn', agentId: 'atlas', interrupts: items, onChatDisabled: vi.fn(), selectQuestion: vi.fn() });
    return <AgentInterruptCard pause={pause} chatDisabled={false} />;
}
const card = () => render(<Card items={interrupts} />);
const choices = () => (resume.mock.calls[0] as unknown[])[3];

// Oracle: a pause goes on once every request of it is decided; each decision shows on its card at once.
describe('AgentInterruptCard with several approvals', () => {
    beforeEach(() => { resume.mockClear(); pending.value = false; });

    it('takes no decision while a resume sent before this view mounted is pending', () => {
        pending.value = true;
        card();
        fireEvent.click(screen.getAllByRole('button', { name: en('agentAllowChat') })[0]);
        expect(resume).not.toHaveBeenCalled();
    });

    it('allowing a tool in this chat decides its other open calls too, and goes on', () => {
        card();
        fireEvent.click(screen.getAllByRole('button', { name: en('agentAllowChat') })[0]);
        expect(resume).toHaveBeenCalledOnce();
        expect(choices()).toEqual([
            { interruptId: 'i1', status: 'resolved', payload: { approved: true, scope: 'chat' } },
            { interruptId: 'i2', status: 'resolved', payload: { approved: true, scope: 'chat' } },
        ]);
    });

    it('a single decision shows on its card and waits for the others; it can be changed', () => {
        card();
        fireEvent.click(screen.getAllByRole('button', { name: en('agentAllowOnce') })[0]);
        expect(resume).not.toHaveBeenCalled();
        expect(screen.getByText(en('agentAllowedOnce'))).toBeVisible();
        expect(screen.getByText(en('agentApprovalWaitingOthers'))).toBeVisible();
        expect(screen.getAllByRole('button', { name: en('agentAllowOnce') })).toHaveLength(1);
        fireEvent.click(screen.getByRole('button', { name: en('agentApprovalChange') }));
        expect(screen.getAllByRole('button', { name: en('agentAllowOnce') })).toHaveLength(2);
        fireEvent.click(screen.getAllByRole('button', { name: en('agentDeny') })[0]);
        fireEvent.click(screen.getByRole('button', { name: en('agentAllowOnce') }));
        expect(choices()).toEqual([
            { interruptId: 'i1', status: 'resolved', payload: { approved: false } },
            { interruptId: 'i2', status: 'resolved', payload: { approved: true, scope: 'once' } },
        ]);
    });

    it('allowing a sub-agent in this chat leaves one with another grant open', () => {
        const agent = (id: string, grantKey: string): AgentInterrupt => ({ id, reason: 'tool_approval', message: '', toolCallId: `c-${id}`,
            metadata: { tool: 'Agent', allowChat: true, request: { originalFunctionCall: { name: 'Agent', args: { description: id } }, toolConfirmation: { payload: { grantKey } } } } });
        render(<Card items={[agent('i1', 'Agent:1:chat'), agent('i2', 'Agent:2:chat'), agent('i3', 'Agent:1:chat')]} />);
        fireEvent.click(screen.getAllByRole('button', { name: en('agentAllowChat') })[0]);
        expect(resume).not.toHaveBeenCalled();
        fireEvent.click(screen.getByRole('button', { name: en('agentDeny') }));
        expect((choices() as { payload: unknown }[]).map(c => c.payload)).toEqual([{ approved: true, scope: 'chat' }, { approved: false }, { approved: true, scope: 'chat' }]);
    });
});
