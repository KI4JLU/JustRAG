import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { AgentApproval, ApprovalResult } from './AgentApproval';
import type { AgentInterrupt } from '../../chatTurns/agent';
import { translations } from '../../i18n/translations';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: keyof typeof translations) => translations[key]?.en ?? key }) }));

const pause = (tool: string, request: object): AgentInterrupt => ({ id: 'i', reason: 'tool_approval', message: '', metadata: { tool, allowChat: true, request } });

it('shows the query of a web search as text, not as JSON arguments', () => {
  const choose = vi.fn();
  render(<AgentApproval pause={pause('web_search', { originalFunctionCall: { args: { query: 'Wetter <b>Gießen</b>' } } })}
    busy={false} allowChat onChoose={choose} />);
  expect(screen.getByRole('heading', { name: translations.agentWebSearchTitle.en })).toBeVisible();
  expect(screen.getByText('Wetter <b>Gießen</b>')).toBeVisible();
  expect(screen.queryByRole('button', { name: new RegExp(translations.agentShowArgs.en) })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: translations.agentAllowOnce.en }));
  expect(choose).toHaveBeenCalledWith({ approved: true, scope: 'once' });
});

it('shows the address of a page read and refuses an empty one', () => {
  render(<AgentApproval pause={pause('web_fetch', { originalFunctionCall: { args: { url: '' } } })} busy={false} allowChat={false} onChoose={vi.fn()} />);
  expect(screen.getByRole('heading', { name: translations.agentWebFetchTitle.en })).toBeVisible();
  expect(screen.getByRole('button', { name: translations.agentAllowOnce.en })).toBeDisabled();
  expect(screen.queryByRole('button', { name: translations.agentAllowChat.en })).toBeNull();
});

it('names the delegated agent and the tools it may use', () => {
  render(<AgentApproval pause={pause('delegate_study_1', { toolConfirmation: { payload: { agent: 'study', tools: ['web_search', 'load_skill'], perCall: false } } })}
    busy={false} allowChat onChoose={vi.fn()} />);
  expect(screen.getByRole('heading', { name: translations.agentDelegateTitle.en.replace('{agent}', 'study') })).toBeVisible();
  expect(screen.getByText(`${translations.agentDelegateTools.en}: ${translations.admAgentTool_web_search.en}, ${translations.admAgentTool_load_skill.en}`)).toBeVisible();
  expect(screen.getByRole('button', { name: translations.agentAllowOnce.en })).toBeEnabled();
});

it('labels a denied web search by its name', () => {
  render(<ApprovalResult approval={{ questionId: 'q', runId: 'r', toolCallId: 'c', tool: 'web_search', approved: false, scope: 'once', automatic: false }} />);
  expect(screen.getByText(translations.agentToolDenied.en.replace('{tool}', translations.admAgentTool_web_search.en))).toBeVisible();
});
