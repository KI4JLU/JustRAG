import type { PluginActivity } from '../../chatTurns/pluginActivity';

export interface ToolUse { name: string; count: number }

// A delegation and a connector call carry the capability's name between a prefix and a hash.
const CAPABILITY = /^(delegate|mcp)_([a-zA-Z0-9_-]{1,30})_[0-9a-f]{20}$/;

/** The thread's tool responses (`toolUse` of the context snapshot), split into subagents and tools. */
export function chatCapabilities(toolUse: readonly ToolUse[] = [], active?: PluginActivity) {
  const tools: ToolUse[] = [];
  const subagents: (ToolUse & { running: boolean })[] = [];
  for (const use of toolUse) {
    const capability = CAPABILITY.exec(use.name);
    if (capability?.[1] === 'delegate') subagents.push({ name: capability[2], count: use.count, running: false });
    else tools.push({ name: capability ? capability[2] : use.name, count: use.count });
  }
  // The answer being written: its delegation has not answered yet, so it is not counted.
  if (active?.kind === 'subagent' && active.name) {
    const known = subagents.find(agent => agent.name === active.name);
    if (known) known.running = true;
    else subagents.push({ name: active.name, count: 0, running: true });
  }
  return { tools, subagents };
}
