import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { AgentApproval, ApprovalResult } from './AgentApproval';
import type { AgentInterrupt, ToolDecision } from '../../chatTurns/agent';
import { translations } from '../../i18n/translations';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: keyof typeof translations) => translations[key].en }) }));
const preview = {
  plugin_id: 'p', plugin: 'Study', skill: 'workdays', path: 'scripts/day.py', commit: 'a'.repeat(40),
  args: ['one argument', ''], stdin: '<b>Friday</b>', command: 'python3 -- scripts/day.py "one argument" ""',
  script: '<img alt="untrusted script" src="x">', script_truncated: true, script_size_bytes: 9456,
};
const pause: AgentInterrupt = { id: 'i', reason: 'tool_approval', message: '', metadata: { tool: 'run_skill_script', allowChat: true,
  request: { toolConfirmation: { payload: preview }, originalFunctionCall: { args: { path: 'unresolved.py' } } } } };

it('shows the resolved command and exact inputs; expands the escaped, bounded server preview', () => {
  render(<AgentApproval pause={pause} busy={false} allowChat onChoose={vi.fn()} />);
  expect(screen.getByRole('heading', { name: /workdays/ })).toBeVisible();
  expect(screen.getByText(/“Study”/)).toBeVisible();
  expect(screen.getByText(preview.command).tagName).toBe('CODE');
  expect(screen.getByText(JSON.stringify(preview.args))).toBeVisible();
  expect(screen.getByText(preview.stdin)).toBeVisible();
  expect(screen.getByTitle(preview.commit)).toHaveTextContent('aaaaaaaa');
  expect(screen.queryByText(preview.script)).toBeNull();
  const button = screen.getByRole('button', { name: new RegExp('^' + translations.agentShowCode.en) });
  fireEvent.click(button);
  expect(button).toHaveAttribute('aria-expanded', 'true');
  expect(screen.getByText(preview.script)).toBeVisible();
  expect(screen.getByText(/9456 bytes/)).toBeVisible();
  expect(screen.queryByRole('img')).toBeNull();
  expect(screen.queryByText('unresolved.py')).toBeNull();
  expect(screen.getByText(translations.pluginScriptChatHint.en)).toBeVisible();
});

it.each<{ label: string; decision: ToolDecision; result: string }>([
  { label: translations.agentAllowOnce.en, decision: { approved: true, scope: 'once' }, result: translations.agentAllowedOnce.en },
  { label: translations.agentAllowChat.en, decision: { approved: true, scope: 'chat' }, result: translations.agentAllowedChat.en },
  { label: translations.agentDeny.en, decision: { approved: false }, result: translations.agentDenied.en },
])('uses the ordinary decision and result for $label', ({ label, decision, result }) => {
  const choose = vi.fn();
  const { rerender } = render(<AgentApproval pause={pause} allowChat busy={false} onChoose={choose} />);
  fireEvent.click(screen.getByRole('button', { name: label }));
  expect(choose).toHaveBeenCalledExactlyOnceWith(decision);
  // Decided: the card says so in its badge at once and offers no second choice.
  const undo = vi.fn();
  rerender(<AgentApproval pause={pause} allowChat busy={false} decision={decision} onChoose={choose} onUndo={undo} waitingOthers />);
  expect(screen.getByText(result)).toBeVisible();
  expect(screen.queryByRole('button', { name: label })).toBeNull();
  expect(screen.getByText(translations.agentApprovalWaitingOthers.en)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: translations.agentApprovalChange.en }));
  expect(undo).toHaveBeenCalledOnce();
  rerender(<ApprovalResult approval={{ runId: 'run', toolCallId: 'call', interruptId: 'i', questionId: 'q',
    tool: 'run_skill_script', approved: decision.approved, scope: decision.approved ? decision.scope : 'once', automatic: false }} />);
  expect(screen.getByText(result)).toBeVisible();
  expect(screen.getByText(/skill script/i)).toBeVisible();
});

it('hides chat-wide consent when unavailable and permits only denial for a missing preview', () => {
  const { rerender } = render(<AgentApproval pause={pause} allowChat={false} busy={false} onChoose={vi.fn()} />);
  expect(screen.getByRole('button', { name: translations.agentAllowOnce.en })).toBeEnabled();
  expect(screen.queryByRole('button', { name: translations.agentAllowChat.en })).toBeNull();
  expect(screen.queryByText(translations.pluginScriptChatHint.en)).toBeNull();
  rerender(<AgentApproval pause={{ ...pause, metadata: { tool: 'run_skill_script' } }} allowChat={false} busy={false} onChoose={vi.fn()} />);
  expect(screen.getByRole('button', { name: translations.agentAllowOnce.en })).toBeDisabled();
  expect(screen.getByRole('button', { name: translations.agentDeny.en })).toBeEnabled();
});
