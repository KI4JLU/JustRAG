import { describe, expect, it } from 'vitest';
import type { Message, TrajectoryEvent } from '../types';
import { mergeTurnAnswer, type TurnAnswer } from './answer';

const call: TrajectoryEvent = { stage: 'decision', decision: 'agent_tool_call', reason: 'web_search', tool_call_id: 'c1' };
const question: Message = { id: 'q', role: 'user', content: 'Wetter?', childIds: [] };

// The oracle is the paused answer's step list: a resumed answer continues it
// until its own steps arrive, so the approved call keeps its row.
describe('mergeTurnAnswer', () => {
  const turn = (patch: Partial<Message>): TurnAnswer => ({
    turnId: 't', questionId: 'q', answerId: 'a', revision: 0, saved: false,
    optimisticAnswer: { role: 'ai', content: '', trajectory: [call] }, patch,
  });

  it('shows a resumed answer with the paused steps before its own arrive', () => {
    const tree = mergeTurnAnswer(new Map([['q', question]]), turn({ content: '', turnStatus: 'running' }));
    expect(tree.get('a')?.trajectory).toEqual([call]);
  });

  it('shows the live steps once they exist', () => {
    const live = [call, { stage: 'reasoning', text: 'Fertig.' }];
    const tree = mergeTurnAnswer(new Map([['q', question]]), turn({ content: '', turnStatus: 'running', trajectory: live }));
    expect(tree.get('a')?.trajectory).toEqual(live);
  });
});
