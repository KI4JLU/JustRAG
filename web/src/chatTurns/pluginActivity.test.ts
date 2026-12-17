import { expect, it } from 'vitest';
import { PluginActivityTracker } from './pluginActivity';

it('names only known plugin tools, assembles a scoped skill name and restores the parent after a nested call', () => {
    const tracker = new PluginActivityTracker();
    const event = (toolCallId: string, type: string, data = {}) => tracker.receive({ toolCallId, type, ...data });
    const parent = { kind: 'subagent', name: 'rechner' };
    expect(event('plain', 'TOOL_CALL_START', { toolCallName: 'internal.model.name' })).toBeUndefined();
    expect(event('parent', 'TOOL_CALL_START', { toolCallName: 'delegate_rechner_12345678901234567890' })).toEqual(parent);
    expect(event('skill', 'TOOL_CALL_START', { toolCallName: 'load_skill' })).toEqual({ kind: 'skill' });
    event('skill', 'TOOL_CALL_ARGS', { delta: '{"name":"00000000-0000-0000-0000-000000000001/' });
    event('skill', 'TOOL_CALL_ARGS', { delta: 'werktage","resource":"private-file.txt"}' });
    expect(event('skill', 'TOOL_CALL_END')).toEqual({ kind: 'skill', name: 'werktage' });
    expect(event('skill', 'TOOL_CALL_RESULT', { content: '<private>' })).toEqual(parent);
    expect(event('parent', 'TOOL_CALL_RESULT')).toBeUndefined();
});
