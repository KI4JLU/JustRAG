export interface PluginActivity {
  kind: 'skill' | 'subagent' | 'connector';
  name?: string;
}

interface ActiveCall {
  activity: PluginActivity;
  args?: string;
}

// Only the capability identifier reaches the typing indicator. Tool arguments and
// results may contain private content. load_skill needs just its validated name.
export class PluginActivityTracker {
  private calls = new Map<string, ActiveCall>();

  receive(event: Record<string, unknown>): PluginActivity | undefined {
    const id = event.toolCallId;
    if (typeof id !== 'string') return this.current();
    if (event.type === 'TOOL_CALL_START' && typeof event.toolCallName === 'string') {
      const match = /^(delegate|mcp)_([a-zA-Z0-9_-]{1,30})_[0-9a-f]{20}$/.exec(event.toolCallName);
      if (match) this.calls.set(id, { activity: { kind: match[1] === 'delegate' ? 'subagent' : 'connector', name: match[2] } });
      if (event.toolCallName === 'load_skill') this.calls.set(id, { activity: { kind: 'skill' }, args: '' });
    }
    const call = this.calls.get(id);
    if (event.type === 'TOOL_CALL_ARGS' && call?.args !== undefined && typeof event.delta === 'string') {
      call.args = call.args.length + event.delta.length <= 2048 ? call.args + event.delta : undefined;
    }
    if (event.type === 'TOOL_CALL_END' && call?.args) {
      try {
        const name = JSON.parse(call.args)?.name;
        if (typeof name === 'string' && /^(?:[0-9a-f-]{36}\/)?[a-z][a-z0-9_-]{0,31}$/.test(name)) {
          call.activity = { kind: 'skill', name: name.split('/').pop() };
        }
      } catch { /* An incomplete argument leaves the generic skill indicator. */ }
      delete call.args;
    }
    if (event.type === 'TOOL_CALL_RESULT') this.calls.delete(id);
    return this.current();
  }

  private current() { return Array.from(this.calls.values()).at(-1)?.activity; }
}
