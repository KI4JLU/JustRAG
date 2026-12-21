import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useChatTurns } from '../../chatTurns/context';
import type { AgentCheckpoint, AgentInterrupt, AgentResume, ElicitationResult, QuestionApproval, ToolDecision } from '../../chatTurns/agent';
import { approvalTool } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';
import { ASK_TOOL } from '../agentSteps/questions';
import { answerTexts, parseQuestionForm } from '../agentQuestion/questionForm';
import { clearQuestionState } from '../agentQuestion/questionDrafts';

/** A decided request of a pause: an approval's decision or the reply to a question. */
export type Decision = ToolDecision | { reply: ElicitationResult };

/** What the turn resumes with for one decided request. */
function resumeEntry(interruptId: string, decision: Decision): AgentResume {
  return { interruptId, status: 'resolved', payload: 'reply' in decision ? decision.reply : decision };
}

/** The paused steps with the replies as the calls' results, as the stored answer will have them (answerSteps). */
function withReplies(steps: TrajectoryEvent[] | undefined, interrupts: AgentInterrupt[], decisions: Record<string, Decision>) {
  const results = interrupts.flatMap((item): TrajectoryEvent[] => {
    const decision = decisions[item.id];
    if (!item.toolCallId || !('reply' in decision)) return [];
    if (!steps?.some(e => e.tool_call_id === item.toolCallId && e.questions)) return []; // the answer's own steps will have the row
    const { reply } = decision;
    const questions = parseQuestionForm(item.metadata?.requestedSchema);
    const answers = reply.action === 'accept' && questions ? answerTexts(questions, reply.content) : undefined;
    return [{ stage: 'decision', decision: 'agent_tool_call_result', reason: ASK_TOOL, tool_call_id: item.toolCallId, ...(answers && { answers }) }];
  });
  return results.length ? [...(steps ?? []), ...results] : steps;
}

export interface PauseDecisions {
  interrupts: AgentCheckpoint['interrupts'] | null | undefined;
  decisions: Readonly<Record<string, Decision>>;
  busy: boolean;
  /** Decides one request; the turn resumes once every request of the pause is decided. */
  decide: (next: Record<string, Decision>) => void;
  /** Takes a decision back while other requests are still open. */
  undo: (id: string) => void;
  /** Resumes at once with these entries (a dead end's choice). */
  resume: (choices: AgentResume[], resumeSteps?: TrajectoryEvent[]) => Promise<void>;
}

/**
 * The decisions a paused agent turn waits for, shared by the request cards
 * (approvals) and the composer's question drawer. `steps` are the paused
 * answer's, which the resumed answer continues. `chatDisabled` is the caller's:
 * a refused chat approval must stay refused.
 */
export function usePauseDecisions({ chatId, turnId, agentId, kbId, interrupts, steps, onChatDisabled, selectQuestion }: {
  chatId: string | undefined; turnId: string | undefined; agentId: string; kbId?: string;
  interrupts: AgentCheckpoint['interrupts'] | null | undefined; steps?: TrajectoryEvent[];
  onChatDisabled: () => void; selectQuestion: (id: string) => void;
}): PauseDecisions {
  const turns = useChatTurns();
  const { t, language } = useTheme();
  const toast = useToast();
  // Keyed by the paused turn: another pause starts with none.
  const [state, setState] = useState<{ turnId?: string; decisions: Record<string, Decision> }>({ decisions: {} });
  const decisions = state.turnId === turnId ? state.decisions : NO_DECISIONS;
  const setDecisions = useCallback((next: Record<string, Decision>) => setState({ turnId, decisions: next }), [turnId]);
  const [sending, setSending] = useState(false);
  // A resume this view did not send (it left and came back meanwhile) keeps it busy too.
  const subscribe = useCallback((fn: () => void) => (chatId && turns?.subscribeAnswers(chatId, fn)) || (() => {}), [turns, chatId]);
  const elsewhere = useSyncExternalStore(subscribe, () => !!chatId && !!turns?.resumePending(chatId));
  const busy = sending || elsewhere;
  useEffect(() => {
    if (!elsewhere || sending || !chatId || !turnId) return;
    const questionId = turns?.chatAnswers(chatId)?.get(turnId)?.questionId;
    let active = true;
    void turns?.resumed(chatId)?.then(admitted => { if (active && admitted && questionId) selectQuestion(questionId); });
    return () => { active = false; };
  }, [elsewhere, sending, chatId, turnId, turns, selectQuestion]);
  const attempt = useRef<{ choice: string; key: string } | null>(null);
  const resume = async (choices: AgentResume[], resumeSteps = steps) => {
    if (!turns || busy || !chatId || !turnId) return;
    setSending(true);
    const answer = turns.chatAnswers(chatId)?.get(turnId);
    const questionId = answer?.questionId;
    const optimistic = choices.flatMap((choice): QuestionApproval[] => {
      const item = interrupts?.find(i => i.id === choice.interruptId);
      const decision = choice.payload;
      if (!questionId || !answer?.runId || !item?.toolCallId || !decision || !('approved' in decision)) return [];
      return [{ runId: answer.runId, toolCallId: item.toolCallId, tool: approvalTool(item), questionId,
        interruptId: item.id, approved: decision.approved, scope: decision.approved ? decision.scope : 'once', automatic: false }];
    });
    try {
      // The same decisions sent again are the same request.
      const identity = JSON.stringify(choices);
      if (attempt.current?.choice !== identity) attempt.current = { choice: identity, key: crypto.randomUUID() };
      await turns.resume(chatId, agentId, attempt.current.key, choices, language, kbId, optimistic, resumeSteps, () => {
        if (questionId) selectQuestion(questionId);
      });
    } catch (error) {
      const { code, status } = errorInfo(error);
      if (code === 'chat_approval_disabled') onChatDisabled();
      // Every request is open again: the cards show their buttons, the drawer its kept answers.
      setDecisions({});
      if (status === 409 && code === 'step_limit_reached') turns.updateAgentActivity(chatId, [], null);
      else toast.error(userErrorMessage(error, t, { fallbackKey: 'chatSendError' }));
      turns.open(chatId);
    } finally {
      setSending(false);
    }
  };
  // A question's drafts go once its pause is gone (resolved here, in another tab, or expired):
  // a resume call that returns is not proof, another one may still be admitting it.
  const asked = useRef<string[]>([]);
  useEffect(() => {
    if (interrupts) {
      asked.current = interrupts.filter(item => item.reason === 'user_question').map(item => item.id);
      return;
    }
    if (interrupts === null || !turnId) {
      asked.current.forEach(clearQuestionState);
      asked.current = [];
    }
  }, [interrupts, turnId]);
  const decide = (next: Record<string, Decision>) => {
    if (busy) return;
    setDecisions(next);
    if (interrupts?.length && interrupts.every(i => next[i.id])) {
      void resume(interrupts.map(i => resumeEntry(i.id, next[i.id])), withReplies(steps, interrupts, next));
    }
  };
  const undo = (id: string) => setDecisions(Object.fromEntries(Object.entries(decisions).filter(([key]) => key !== id)));
  return { interrupts, decisions, busy, decide, undo, resume };
}

const NO_DECISIONS: Record<string, Decision> = {};
