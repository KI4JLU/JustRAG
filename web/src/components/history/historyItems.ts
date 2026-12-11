import type { ChatEntry, GeneratedContent } from '../../types';

export type HistoryKind = 'chat' | 'artifact' | 'research';

export interface HistoryItem {
  id: string;
  kind: HistoryKind;
  title: string;
  createdAt: string;
  /** Last activity: a chat's `updatedAt`, else the creation date. */
  updatedAt: string;
  /** Nur bei kind === 'artifact': der Artefakttyp für Icon und Label. */
  artifactType?: GeneratedContent['type'];
  /** Nur bei Chats: der Chat ist ein Zweig eines anderen. */
  branched?: boolean;
  /** Die Rohdaten für den Klick-Handler. */
  source: ChatEntry | GeneratedContent;
}

/**
 * A chat of the old research kinds: the worker moves them into the library
 * and the chat route no longer opens them, so no list offers one meanwhile.
 */
export function isLegacyResearchChat(type: string | undefined): boolean {
  return type === 'research' || type === 'academic-research' || type === 'academic_research';
}

function chatKind(type: string | undefined): HistoryKind {
  // A chat of the removed academic import counts as research: not a chat.
  // The backend stores 'academic-research' (hyphen); the underscore is kept
  // for any client-side value that still uses it.
  if (isLegacyResearchChat(type)) return 'research';
  return 'chat';
}

export function chatHistoryItem(c: ChatEntry): HistoryItem {
  return {
    id: c.id,
    kind: chatKind(c.type),
    title: c.title,
    createdAt: c.createdAt,
    updatedAt: c.updatedAt ?? c.createdAt,
    branched: !!c.branchedFromChatId,
    source: c,
  };
}

/**
 * Führt die vier Verlaufsquellen zu einer chronologischen Liste zusammen.
 *
 * Bis 2026-08 standen Artefakte und Research-Sessions in der oberen Hälfte der
 * rechten Seitenleiste und Chats in der unteren — zwei Listen, die man nicht
 * gegeneinander lesen konnte. Der Klick-Zielreiter unterscheidet sich weiter
 * je Art (siehe HistoryPanel), die Darstellung nicht mehr.
 */
export function buildHistoryItems(input: {
  chats: ChatEntry[];
  generatedContent: GeneratedContent[];
}): HistoryItem[] {
  const items: HistoryItem[] = [
    ...input.chats.map(chatHistoryItem),
    ...input.generatedContent.map(g => ({
      id: g.id,
      kind: 'artifact' as const,
      title: g.title,
      createdAt: g.createdAt,
      updatedAt: g.createdAt,
      artifactType: g.type,
      source: g,
    })),
  ];
  return items.sort(
    (a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime(),
  );
}
