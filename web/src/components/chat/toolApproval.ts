import type { AgentInterrupt } from '../../chatTurns/agent';

/** What a built-in agent tool's approval card shows instead of raw arguments. */
export interface ToolApprovalView {
  title: string;
  description: string;
  /** The value the user approves (a search query, an address); shown as text. */
  subject?: string;
  /** The tools a delegated agent may use. */
  tools?: string[];
}

/** Display name of a tool in approval cards and results. */
export function toolLabel(tool: string, t: (key: string) => string) {
  if (tool === 'run_skill_script') return t('pluginScriptTool');
  if (tool === 'web_search') return t('admAgentTool_web_search');
  if (tool === 'web_fetch') return t('admAgentTool_web_fetch');
  if (tool.startsWith('delegate_')) return t('agentDelegateTool');
  return tool;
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
  if (tool.startsWith('delegate_')) {
    const payload = (request?.toolConfirmation?.payload ?? {}) as { agent?: unknown; tools?: unknown };
    const agent = typeof payload.agent === 'string' ? payload.agent : '';
    const tools = Array.isArray(payload.tools) ? payload.tools.filter((x): x is string => typeof x === 'string') : [];
    return {
      title: t('agentDelegateTitle').replace('{agent}', () => agent), description: t('agentDelegateExplain'),
      tools: tools.map(name => name === 'load_skill' || name === 'kb_search' || name === 'code_exec'
        ? t('admAgentTool_' + name) : toolLabel(name, t)),
    };
  }
  return undefined;
}
