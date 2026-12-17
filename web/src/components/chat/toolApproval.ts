import type { AgentInterrupt } from '../../chatTurns/agent';
import { TOOL_LABELS } from '../admin/agentSettings';
import { AGENT_TOOL } from '../agentSteps/subagents';

/** What a built-in agent tool's approval card shows instead of raw arguments. */
export interface ToolApprovalView {
  title: string;
  description: string;
  /** The value the user approves (a search query, an address); shown as text. */
  subject?: string;
  /** The tools a delegated agent may use. */
  tools?: string[];
  /** A sub-agent's full task, folded under the card's lines. */
  prompt?: string;
}

/** Display name of a tool in approval cards and results. */
export function toolLabel(tool: string, t: (key: string) => string) {
  if (tool === 'run_skill_script') return t('pluginScriptTool');
  if (tool === 'web_search') return t('admAgentTool_web_search');
  if (tool === 'web_fetch') return t('admAgentTool_web_fetch');
  if (tool === AGENT_TOOL) return t('verbAgent');
  if (tool === 'TodoWrite') return t('admAgentTool_TodoWrite');
  if (tool === 'Write' || tool === 'Edit' || tool === 'Bash' || tool === 'SendUserFile') return t(TOOL_LABELS[tool]);
  if (tool.startsWith('delegate_')) return t('agentDelegateTool');
  return tool;
}

/** A tool's name in the list of a card: a connector tool without its id. */
function toolName(name: string, t: (key: string) => string) {
  return TOOL_LABELS[name] ? t(TOOL_LABELS[name]) : /^mcp_(.+)_[0-9a-f]{20}$/.exec(name)?.[1] ?? toolLabel(name, t);
}

/**
 * The card of a web tool or a plugin agent delegation; undefined for every
 * other tool, which keeps the generic arguments view.
 */
export function toolApprovalView(pause: AgentInterrupt, tool: string, t: (key: string) => string): ToolApprovalView | undefined {
  const request = pause.metadata?.request as { originalFunctionCall?: { args?: Record<string, unknown> }; toolConfirmation?: { payload?: unknown } } | undefined;
  const args = request?.originalFunctionCall?.args ?? {};
  if (tool === 'web_search') {
    return { title: t('agentWebSearchTitle'), description: t('agentWebSearchExplain'), subject: typeof args.query === 'string' ? args.query : '' };
  }
  if (tool === 'web_fetch') {
    return { title: t('agentWebFetchTitle'), description: t('agentWebFetchExplain'), subject: typeof args.url === 'string' ? args.url : '' };
  }
  if (tool === AGENT_TOOL || tool.startsWith('delegate_')) {
    const payload = (request?.toolConfirmation?.payload ?? {}) as { agent?: unknown; plugin?: unknown; tools?: unknown };
    // Two plugins can define an agent of one name: the card names the plugin too.
    const agent = (typeof payload.agent === 'string' ? payload.agent : '') + (typeof payload.plugin === 'string' && payload.plugin ? ` (${payload.plugin})` : '');
    const tools = Array.isArray(payload.tools) ? payload.tools.filter((x): x is string => typeof x === 'string') : [];
    if (tool === AGENT_TOOL) {
      const text = (value: unknown) => (typeof value === 'string' ? value.trim() : '');
      const task = text(args.description);
      return {
        title: task ? t('agentSubtaskTitle').replace('{task}', () => task) : t('agentSubtaskTitleBare'),
        description: agent && agent !== 'general-purpose' ? `${t('agentSubtaskAgent')}: ${agent}. ${t('agentSubtaskExplain')}` : t('agentSubtaskExplain'),
        // The tools that would ask; none when only the admin's level for Agent asks.
        tools: tools.length ? tools.map(name => toolName(name, t)) : undefined,
        prompt: text(args.prompt) || undefined,
      };
    }
    return {
      title: t('agentDelegateTitle').replace('{agent}', () => agent), description: t('agentDelegateExplain'),
      tools: tools.map(name => TOOL_LABELS[name] ? t(TOOL_LABELS[name]) : toolLabel(name, t)),
    };
  }
  return undefined;
}
