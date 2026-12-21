import type { Message, MessageAttachment } from '../../types';

/** The files the chat's answers made, each once, oldest first: the Files panel's list and the details card's results. */
export function answerFiles(messages: readonly Message[]): MessageAttachment[] {
  const outputs = new Map<string, MessageAttachment>();
  for (const message of messages) {
    if (message.role === 'ai') for (const file of message.attachments ?? []) {
      outputs.set(JSON.stringify([file.userFileId, file.name]), file);
    }
  }
  return [...outputs.values()];
}
