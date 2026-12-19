import type { MessageAttachment } from '../types';

/**
 * A question handed from the search palette („Atlas fragen") to the agent
 * chat: the palette starts a new chat and leaves the question here — its text,
 * the files already uploaded and the topics picked in the palette's composer;
 * the new chat takes it once (`takePendingAgentPrompt`), attaches the topics
 * and sends it as its first message. Module state, like the palette's own open
 * flag (`useSearchPalette`).
 */
export interface PendingAgentPrompt {
  text: string;
  attachments: MessageAttachment[];
  topicIds: readonly string[];
}

let pending: PendingAgentPrompt | null = null;
const listeners = new Set<() => void>();

export function setPendingAgentPrompt(prompt: PendingAgentPrompt): void {
  pending = prompt.text.trim() ? prompt : null;
  listeners.forEach(notify => notify());
}

/** The waiting question, removed: it is sent once. */
export function takePendingAgentPrompt(): PendingAgentPrompt | null {
  const prompt = pending;
  pending = null;
  return prompt;
}

export function subscribePendingAgentPrompt(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function hasPendingAgentPrompt(): boolean {
  return pending !== null;
}
