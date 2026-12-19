import { describe, expect, it } from 'vitest';
import type { TrajectoryEvent } from '../types';
import { continuedSteps, MAX_THINKING_RUNES, SeededThinking, ToolStepTracker, unmovedText, withNote, withThinking } from './toolSteps';

// The oracle is the stored step list (answerSteps on the server): one
// agent_tool_call per call id with its search text, its result after it.
describe('ToolStepTracker', () => {
  it('turns the AG-UI tool call events into tool steps', () => {
    const tracker = new ToolStepTracker();
    let steps: TrajectoryEvent[] = [];
    const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c1', toolCallName: 'web_search' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c1', delta: '{"query":"Wetter' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c1', delta: ' Gießen"}' });
    apply({ type: 'TOOL_CALL_END', toolCallId: 'c1' });
    apply({ type: 'TOOL_CALL_START', toolCallId: 'x', toolCallName: 'adk_request_confirmation' });
    apply({ type: 'TOOL_CALL_START', toolCallId: 's', toolCallName: 'load_skill' });
    // The approved call runs again under its id.
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c1', toolCallName: 'web_search' });
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'c1', content: 'private' });
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'c1', content: 'private' });
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c2', toolCallName: 'code_exec' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c2', delta: '{"code":"print(1)","query":"im Code"}' });
    apply({ type: 'TOOL_CALL_END', toolCallId: 'c2' });
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c3', toolCallName: 'calculator' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c3', delta: '{"expression":"6*7"}' });
    apply({ type: 'TOOL_CALL_END', toolCallId: 'c3' });
    // A reader without citations gets "{}" (the server's filter): no preview.
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c4', toolCallName: 'kb_search' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c4', delta: '{}' });
    apply({ type: 'TOOL_CALL_END', toolCallId: 'c4' });
    expect(steps).toEqual([
      { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1', query: 'Wetter Gießen' },
      { stage: 'decision', decision: 'agent_tool_call_result', reason: 'web_search', tool_call_id: 'c1' },
      // Code stays with its approval, as in the stored step.
      { stage: 'decision', decision: 'agent_tool_call', reason: 'code_exec', tool_call_id: 'c2' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'calculator', tool_call_id: 'c3', args: '{"expression":"6*7"}' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', tool_call_id: 'c4' },
    ]);
  });

  // Oracle: TestAnswerStepBuilderFileToolQueries, the stored rows of the same calls.
  it('names the file path or pattern of a file tool', () => {
    const tracker = new ToolStepTracker();
    let steps: TrajectoryEvent[] = [];
    const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    const run = (id: string, name: string, args: unknown) => {
      apply({ type: 'TOOL_CALL_START', toolCallId: id, toolCallName: name });
      apply({ type: 'TOOL_CALL_ARGS', toolCallId: id, delta: JSON.stringify(args) });
      apply({ type: 'TOOL_CALL_END', toolCallId: id });
    };
    run('r1', 'Read', { file_path: '/skills/research/references/researcher.md', offset: 5 });
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'r1', content: '{"result":"     5\\tx"}' });
    run('g1', 'Glob', { pattern: '**/*.md', path: '/skills' });
    run('g2', 'Grep', { pattern: 'needle', path: '/skills/research', '-i': true });
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'g2', content: '{"error":"No file or directory at /skills/research."}' });
    expect(steps).toEqual([
      { stage: 'decision', decision: 'agent_tool_call', reason: 'Read', query: '/skills/research/references/researcher.md', tool_call_id: 'r1' },
      { stage: 'decision', decision: 'agent_tool_call_result', reason: 'Read', tool_call_id: 'r1' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'Glob', query: '**/*.md', tool_call_id: 'g1' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'Grep', query: 'needle', tool_call_id: 'g2' },
      { stage: 'decision', decision: 'agent_tool_call_failed', reason: 'Grep', tool_call_id: 'g2' },
    ]);
  });

  // Oracle: TestAnswerStepBuilderSearchTopics, the stored row of the same calls.
  it('names the topics an agent search went through; a topic chat search has none', () => {
    const tracker = new ToolStepTracker();
    let steps: TrajectoryEvent[] = [];
    const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    const run = (id: string, args: unknown) => {
      apply({ type: 'TOOL_CALL_START', toolCallId: id, toolCallName: 'kb_search' });
      apply({ type: 'TOOL_CALL_ARGS', toolCallId: id, delta: JSON.stringify(args) });
      apply({ type: 'TOOL_CALL_END', toolCallId: id });
    };
    run('s1', { query: 'KI-Strategie', topicIds: ['AB-1', 'cd-2', 'ab-1'] });
    run('s2', { query: 'KI-Strategie' });
    expect(steps).toEqual([
      { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', tool_call_id: 's1', query: 'KI-Strategie', topics: ['ab-1', 'cd-2'] },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'kb_search', tool_call_id: 's2', query: 'KI-Strategie' },
    ]);
  });

  // Oracle: the server's truncatePreview, 200 UTF-8 bytes on a character boundary.
  it('cuts a long search text where the stored step does', () => {
    const tracker = new ToolStepTracker();
    let steps: TrajectoryEvent[] = [];
    const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c1', toolCallName: 'web_search' });
    apply({ type: 'TOOL_CALL_ARGS', toolCallId: 'c1', delta: JSON.stringify({ query: 'ä'.repeat(150) + 'x'.repeat(3000) }) });
    apply({ type: 'TOOL_CALL_END', toolCallId: 'c1' });
    expect(steps[0].query).toBe('ä'.repeat(100) + '…');
  });
});

describe('withThinking', () => {
  it('extends the stretch it continues and starts a new one after a tool call', () => {
    let steps: TrajectoryEvent[] = [];
    steps = withThinking(steps, 'Ich ');
    steps = withThinking(steps, 'suche.');
    steps = [...steps, { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1' }];
    steps = withThinking(steps, 'Fertig.');
    expect(steps).toEqual([
      { stage: 'reasoning', text: 'Ich suche.' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1' },
      { stage: 'reasoning', text: 'Fertig.' },
    ]);
  });

  // Oracle: answerSteps on the server skips ADK's confirmation sentinel; the live rows do too.
  it('keeps a call that waits for its approval without a result', () => {
    const tracker = new ToolStepTracker();
    let steps: TrajectoryEvent[] = [];
    const apply = (event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    apply({ type: 'TOOL_CALL_START', toolCallId: 'c1', toolCallName: 'web_search' });
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'c1', content: JSON.stringify({ error: 'tool "web_search": requires confirmation, please approve or reject' }) });
    expect(steps.map(s => s.decision)).toEqual(['agent_tool_call']);
    // Any other error fails the call, as the stored step list says.
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'c1', content: '{"error":"boom"}' });
    expect(steps.map(s => s.decision)).toEqual(['agent_tool_call', 'agent_tool_call_failed']);
    apply({ type: 'TOOL_CALL_RESULT', toolCallId: 'c1', content: '{"result":"late"}' });
    expect(steps).toHaveLength(2);
  });
});

// Oracle: the server's bound (maxThinkingRunes, trajectoryRecorder.think / answerStepBuilder.think):
// the overflowing delta is cut with "…", later text is dropped, a later stretch is marked "…" once.
describe('withThinking past the bound', () => {
  it('cuts and marks as the stored thinking does', () => {
    let steps = withThinking([], 'ä'.repeat(MAX_THINKING_RUNES - 2));
    steps = withThinking(steps, 'abcd');
    steps = withThinking(steps, 'später');
    steps = [...steps, { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1' }];
    steps = withThinking(steps, ' ');
    steps = withThinking(steps, 'noch');
    steps = withThinking(steps, 'mehr');
    expect(steps.map(s => s.text?.slice(-3))).toEqual(['äab…'.slice(-3), undefined, '…']);
    expect(steps).toHaveLength(3);
  });
});

// Oracle: the reloaded stretches — replayed thinking already in them is not shown twice; new thinking is, whole.
describe('SeededThinking', () => {
  it('drops a replayed stretch the reload already holds and passes new ones whole', () => {
    const seeded = new SeededThinking([
      { stage: 'reasoning', text: 'Ich suche das Wetter.' },
      { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1' },
    ]);
    expect(seeded.receive('r1', 'Ich suche ')).toBe('');
    expect(seeded.receive('r1', 'das Wetter.')).toBe('');
    // A new message that starts like the old one is held only until it differs.
    expect(seeded.receive('r2', 'Ich ')).toBe('');
    expect(seeded.receive('r2', 'fasse zusammen.')).toBe('Ich fasse zusammen.');
    expect(seeded.receive('r2', ' Fertig.')).toBe(' Fertig.');
    expect(new SeededThinking([]).receive('r3', 'Ich suche ')).toBe('Ich suche ');
  });
});

// The oracle is the server's step list (answerStepBuilder.note).
describe('withNote', () => {
  it('puts the text before a tool call into the steps, once per call', () => {
    const steps = withNote([{ stage: 'reasoning', text: 'hm' }], ' Ich suche. ', { toolCallId: 'c1' });
    expect(steps).toEqual([{ stage: 'reasoning', text: 'hm' }, { stage: 'agent_note', text: 'Ich suche.', tool_call_id: 'c1' }]);
    expect(withNote(steps, 'Ich suche.', { toolCallId: 'c1' })).toBe(steps);
    expect(withNote(steps, '', { toolCallId: 'c2' })).toBe(steps);
  });

  it('does not show a checkpoint text its steps already hold', () => {
    const steps: TrajectoryEvent[] = [{ stage: 'agent_note', text: 'Ich suche.', tool_call_id: 'c1' }];
    expect(unmovedText('Ich suche. ', steps)).toBe('');
    expect(unmovedText('Die Antwort', steps)).toBe('Die Antwort');
    expect(unmovedText('Ich suche.', undefined)).toBe('Ich suche.');
  });
});

describe('continuedSteps', () => {
  it('keeps the finished steps, closes the open calls and drops the time worked', () => {
    const step = (decision: string, id: string, parent?: string): TrajectoryEvent =>
      ({ stage: 'decision', decision, reason: 'web_search', tool_call_id: id, ...(parent && { parent_call_id: parent }) });
    const done = [step('agent_tool_call', 'c1'), step('agent_tool_call_result', 'c1'), step('agent_tool_call', 'a1'), step('agent_tool_call', 'c1', 'a1')];
    expect(continuedSteps([...done, { stage: 'agent_worked', duration_ms: 5 }]))
      .toEqual([...done, step('agent_tool_call_failed', 'a1'), step('agent_tool_call_failed', 'c1', 'a1')]);
    expect(continuedSteps(undefined)).toEqual([]);
  });
});
