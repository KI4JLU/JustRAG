import type { AgentInterrupt } from './agent';
import { withThinking } from './toolSteps';
import type { Message, TrajectoryEvent } from '../types';
import { addMessageToTree, remapMessageId, removeSubtree, updateMessageInTree } from '../utils/messageTree';

export interface TurnAnswer {
  runId?: string;
  interrupts?: AgentInterrupt[];
  contextProgress?: { compacting: boolean; refreshKey?: string };
  turnId: string;
  answerId?: string;
  questionId?: string;
  optimisticQuestion?: Message;
  optimisticAnswer?: Message;
  persistedPath?: Message[];
  patch: Partial<Message>;
  enhancedQuery?: string;
  revision: number;
  saved: boolean;
  // The patch already contains the committed answer. Replay can add post-response data.
  reconciled?: boolean;
  stopping?: boolean;
}

export function savedAnswerMetadata(message?: Message): Partial<Message> {
  return {
    attachments: message?.attachments, sources: message?.sources, reasoning: message?.reasoning, trajectory: message?.trajectory,
    verification: message?.verification, followUpQuestions: message?.followUpQuestions,
    structured_table: message?.structured_table, conflicts: message?.conflicts,
  };
}

// Refinement is the only post-response work that appends trajectory steps.
function isRefinement(entry: TrajectoryEvent) {
  return entry.stage === 'refine_start' || entry.stage === 'refine_complete';
}

export function reconcileAnswerPatch(patch: Partial<Message>, saved: Message): Partial<Message> {
  const lateSteps = patch.trajectory?.filter(entry => isRefinement(entry)
    && !saved.trajectory?.some(step => step.stage === entry.stage));
  const refined = lateSteps?.find(entry => entry.stage === 'refine_complete')?.refined_text;
  return {
    ...patch,
    ...savedAnswerMetadata(saved),
    content: refined || saved.content,
    turnStatus: saved.turnStatus,
    turnReason: saved.turnReason ?? null,
    trajectory: lateSteps?.length ? [...(saved.trajectory ?? []), ...lateSteps] : saved.trajectory,
    followUpQuestions: patch.followUpQuestions ?? saved.followUpQuestions,
    verification: patch.verification ?? saved.verification,
  };
}

/** Apply the chat wire's answer fields to a single turn. */
export function applyAnswerFrame(answer: TurnAnswer, event: Record<string, unknown>): TurnAnswer {
  const patch = { ...answer.patch };
  if (!answer.reconciled) {
    if (typeof event.replaceText === 'string') patch.content = event.replaceText;
    else if (typeof event.content === 'string') patch.content = (patch.content ?? '') + event.content;
    if (Array.isArray(event.sources)) patch.sources = event.sources as Message['sources'];
    if (typeof event.reasoning === 'string') {
      patch.reasoning = (patch.reasoning ?? '') + event.reasoning;
      // Each stretch of thinking is its own step, with its text, as the server stores it.
      // A resumed answer continues the paused one's steps (mergeTurnAnswer seeds them).
      if (event.reasoning) patch.trajectory = withThinking(patch.trajectory ?? answer.optimisticAnswer?.trajectory ?? [], event.reasoning);
    }
    if (event.structuredTable) patch.structured_table = event.structuredTable as Message['structured_table'];
    if (Array.isArray(event.conflicts)) patch.conflicts = event.conflicts as Message['conflicts'];
  }
  if (event.deepSearch) patch.isDeepSearch = true;
  if (event.agentTrajectory) {
    const entry = event.agentTrajectory as TrajectoryEvent;
    const steps = patch.trajectory ?? [];
    if (!answer.reconciled || (isRefinement(entry) && !steps.some(step => step.stage === entry.stage))) {
      patch.trajectory = [...steps, entry];
      if (entry.stage === 'refine_complete' && entry.refined_text) patch.content = entry.refined_text;
    }
  }
  if (Array.isArray(event.followUpQuestions)) patch.followUpQuestions = event.followUpQuestions as string[];
  if (event.verification) patch.verification = event.verification as Message['verification'];

  return {
    ...answer,
    patch,
    questionId: typeof event.userMessageId === 'string' ? event.userMessageId : answer.questionId,
    answerId: typeof event.aiMessageId === 'string' ? event.aiMessageId : answer.answerId,
    enhancedQuery: typeof event.enhancedQuery === 'string' && answer.optimisticQuestion ? event.enhancedQuery : answer.enhancedQuery,
    saved: answer.saved || typeof event.aiMessageId === 'string',
  };
}

export function mergeTurnAnswer(tree: Map<string, Message>, turn: TurnAnswer): Map<string, Message> {
  const { questionId, answerId, optimisticQuestion, optimisticAnswer, persistedPath, enhancedQuery, patch } = turn;
  const tempQuestion = optimisticQuestion?.id;
  const tempAnswer = optimisticAnswer?.id;
  if (questionId && tempQuestion && tree.has(tempQuestion)) {
    tree = tree.has(questionId) ? removeSubtree(tree, tempQuestion) : remapMessageId(tree, tempQuestion, questionId);
  }
  if (questionId && optimisticQuestion && !tree.has(questionId)) {
    tree = addMessageToTree(tree, { ...optimisticQuestion, id: questionId });
  }
  if (answerId && tempAnswer && tree.has(tempAnswer)) {
    tree = tree.has(answerId) ? removeSubtree(tree, tempAnswer) : remapMessageId(tree, tempAnswer, answerId);
  }
  if (persistedPath) {
    for (const message of persistedPath) {
      if (!tree.has(message.id!)) tree = addMessageToTree(tree, message);
    }
  }
  if (answerId && questionId && !tree.has(answerId) && tree.has(questionId)) {
    tree = addMessageToTree(tree, { ...optimisticAnswer, id: answerId, role: 'ai', content: '', parentMessageId: questionId });
  }
  const id = answerId ?? tempAnswer;
  if (!id) return tree;
  const existing = tree.get(id);
  if (!existing || (patch.turnStatus === 'running' && existing.turnStatus && existing.turnStatus !== 'running')) return tree;
  if (enhancedQuery && questionId) {
    const enhancedId = `temp-enhanced-${turn.turnId}`;
    const question = tree.get(questionId);
    if (question && !tree.has(enhancedId) && tree.get(id)?.parentMessageId === questionId) {
      tree = new Map(tree);
      tree.set(questionId, { ...question, childIds: question.childIds?.map(child => child === id ? enhancedId : child) });
      tree.set(enhancedId, { id: enhancedId, parentMessageId: questionId, role: 'user', content: `✨ ${enhancedQuery}`, isEnhanced: true, childIds: [id] });
      tree.set(id, { ...tree.get(id)!, parentMessageId: enhancedId });
    }
  }
  // A resumed answer shows the paused answer's steps until its own arrive.
  const seeded = patch.trajectory == null && optimisticAnswer?.trajectory ? { ...patch, trajectory: optimisticAnswer.trajectory } : patch;
  return updateMessageInTree(tree, id, seeded);
}
