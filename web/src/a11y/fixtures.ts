/* The API the scans run against.
 *
 * The page scan drives the BUILT app in a real browser and answers every
 * `/api/**` request from this table, at the network boundary — the same seam
 * `.storybook/mockApi.ts` uses for stories, one layer lower. No backend, no
 * database, no seed: a scan is deterministic and runs on any machine.
 *
 * WHY TYPED. Every body is typed with the app's own wire types
 * (`src/types`, `notifications/api`, `hooks/useLibraryFiles`), so a renamed or
 * removed field breaks `tsc -b` here instead of silently scanning an empty
 * page. A body for an endpoint whose shape is not exported as a type is
 * documented at the entry with the call site it mirrors.
 *
 * WHAT HAPPENS TO WHAT IS NOT HERE. An unmatched request is answered 404 and
 * recorded; `unmocked` lists them and every scan writes them to the report, so
 * a screen that started calling a new endpoint is visible rather than
 * rendered half-empty without anyone noticing.
 */
import type { AppNotification, NotificationPage, UnreadState } from '../notifications/api';
import type { LibraryFile } from '../hooks/useLibraryFiles';
import type { ChatListEntry, FileEntry, KnowledgeBase, Message, SafeAIConfig, User } from '../types';

export const USER = { id: 'a11y-user', username: 'grace', role: 'user', firstName: 'Grace', lastName: 'Hopper' } satisfies User;
export const ADMIN = { ...USER, id: 'a11y-admin', username: 'ada', role: 'admin', firstName: 'Ada', lastName: 'Lovelace' } satisfies User;

const NOW = '2026-12-01T09:00:00.000Z';

/** Fixed ids: the paths of the scanned routes are built from them. */
export const OWN_KB_ID = '6f0c7a1e-3b52-4a8e-9a43-0d1f6c2b7e01';
export const SHARED_KB_ID = '6f0c7a1e-3b52-4a8e-9a43-0d1f6c2b7e02';
export const GLOBAL_KB_ID = '6f0c7a1e-3b52-4a8e-9a43-0d1f6c2b7e03';
export const CHAT_ID = '9b1d2c3e-4f50-4a61-8b72-0c3d4e5f6a01';

function kb(overrides: Partial<KnowledgeBase> & Pick<KnowledgeBase, 'id' | 'name'>): KnowledgeBase {
  return {
    description: null, userId: USER.id, createdAt: NOW, isPro: false, aiConfigId: null, chatModel: null,
    embeddingModel: null, rerankModel: null, ttsModel: null, language: 'de', fileCount: 3, failedFileCount: 0,
    processingFileCount: 0, turnCount: 4, lastActivityAt: NOW, lastIngestedAt: NOW, memberCount: 1, myRole: 'owner',
    effectiveRole: 'owner', roleOrigin: 'member', isFavorite: false, userCategoryIds: [], visibility: 'private',
    ...overrides,
  };
}

export const KBS: KnowledgeBase[] = [
  kb({ id: OWN_KB_ID, name: 'Prüfungsordnungen', description: 'Ordnungen und Satzungen der Fachbereiche.', isFavorite: true }),
  kb({
    id: SHARED_KB_ID, name: 'Forschungsdatenmanagement', description: 'Leitfäden und Checklisten.', userId: 'someone-else',
    ownerFirstName: 'Alan', ownerLastName: 'Turing', ownerUsername: 'alan', memberCount: 4, myRole: 'edit',
    effectiveRole: 'edit', roleOrigin: 'member',
  }),
];

export const GLOBAL_KBS: KnowledgeBase[] = [
  kb({
    id: GLOBAL_KB_ID, name: 'Studienberatung', description: 'Fragen rund um Bewerbung und Einschreibung.', userId: null,
    isGlobal: true, isPublished: true, visibility: 'public', myRole: undefined, effectiveRole: 'view', roleOrigin: 'public',
  }),
];

export const CHATS: ChatListEntry[] = [
  {
    id: CHAT_ID, kbId: OWN_KB_ID, userId: USER.id, title: 'Fristen für die Anmeldung', type: 'chat', createdAt: NOW,
    updatedAt: NOW, kbName: 'Prüfungsordnungen', kbVisibility: 'private', kbRole: 'owner',
  },
  {
    id: '9b1d2c3e-4f50-4a61-8b72-0c3d4e5f6a02', kbId: SHARED_KB_ID, userId: USER.id, title: 'Metadatenstandards', type: 'chat',
    createdAt: NOW, updatedAt: NOW, kbName: 'Forschungsdatenmanagement', kbVisibility: 'private', kbRole: 'edit',
  },
];

export const LIBRARY_FILES: LibraryFile[] = [
  { id: 'f1', name: 'Pruefungsordnung.pdf', mime: 'application/pdf', size: 482_113, createdAt: NOW, origin: 'upload', kbs: [{ kbId: OWN_KB_ID, fileId: 'c1', status: 'completed' }] },
  { id: 'f2', name: 'Checkliste.docx', mime: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', size: 51_200, createdAt: NOW, origin: 'upload', kbs: [] },
  { id: 'f3', name: 'Hinweise.md', mime: 'text/markdown', size: 4_096, createdAt: NOW, origin: 'text', kbs: [] },
];

export const NOTIFICATIONS: AppNotification[] = [
  { id: 'n1', type: 'kb_shared', category: 'shares', createdAt: NOW, kbId: SHARED_KB_ID, actor: { id: 'u2', name: 'Alan Turing' }, data: { kbName: 'Forschungsdatenmanagement', role: 'edit' } },
  { id: 'n2', type: 'ingest_completed', category: 'processing', createdAt: NOW, readAt: NOW, kbId: OWN_KB_ID, data: { kbName: 'Prüfungsordnungen', fileName: 'Pruefungsordnung.pdf' } },
];

/** GET /api/chats/{id}/messages (hooks/useChat.ts): a question and its answer, in order. */
export const MESSAGES: Message[] = [
  { id: 'm1', role: 'user', content: 'Bis wann muss ich mich zur Abschlussarbeit anmelden?', createdAt: NOW },
  {
    id: 'm2', parentMessageId: 'm1', role: 'ai', createdAt: NOW,
    content: 'Die Anmeldung muss spätestens **sechs Wochen** vor dem gewünschten Abgabetermin beim Prüfungsamt eingehen.',
  },
];

/** GET /api/kb/{id}/files: the topic's own copies of the library files. */
export const KB_FILES: FileEntry[] = [
  { id: 'c1', name: 'Pruefungsordnung.pdf', type: 'application/pdf', status: 'completed', progress: 100, origin: 'upload', createdAt: NOW, userFileId: 'f1' },
  { id: 'c2', name: 'Fristenuebersicht.xlsx', type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', status: 'completed', progress: 100, origin: 'upload', createdAt: NOW },
  { id: 'c3', name: 'Merkblatt.pdf', type: 'application/pdf', status: 'error', progress: 40, origin: 'upload', createdAt: NOW, errorStage: 'parse', errorMessage: 'Die Datei konnte nicht gelesen werden.' },
];

/** GET /api/public/configs: the model providers a topic can use (hooks/useKbSettings.ts). */
export const AI_CONFIGS: SafeAIConfig[] = [{
  id: 'cfg-1', name: 'Standard', provider: 'openai', is_active: true, chat_models: ['chat-model'],
  embedding_models: ['embedding-model'], rerank_models: [], tts_models: [], reasoning_models: [],
}];

const UNREAD = { count: 1, announcements: 0 } satisfies UnreadState;
const NOTIFICATION_PAGE = {
  items: NOTIFICATIONS, counts: { all: 2, topics: 0, shares: 1, processing: 1, announcements: 0 },
} satisfies NotificationPage;

/** One request as the scan sees it. */
export interface MockRequest {
  method: string;
  url: URL;
}

export interface MockReply {
  status?: number;
  /** Omitted: no content. A string is sent as is, anything else as JSON. */
  body?: unknown;
  contentType?: string;
}

type Responder = MockReply | ((req: MockRequest) => MockReply);

interface Entry {
  method: string;
  path: string | RegExp;
  reply: Responder;
}

const json = (body: unknown): MockReply => ({ status: 200, body });

/**
 * The table. Keyed by method and path (a RegExp for ids); the first match wins.
 * `base` is what every signed-in screen asks for.
 */
function table(user: User): Entry[] {
  return [
    { method: 'GET', path: `/api/users/${user.id}`, reply: json({ id: user.id, firstName: user.firstName, lastName: user.lastName, email: 'grace@example.org' }) },
    { method: 'GET', path: '/api/site-config', reply: json({}) },
    { method: 'GET', path: '/api/public/configs', reply: json(AI_CONFIGS) },
    { method: 'GET', path: '/api/user/policy-acceptance', reply: json({ version: '', required: false }) },
    { method: 'GET', path: '/api/translator/config', reply: { status: 403, body: { error: 'forbidden' } } },
    // The server-sent events stream: 204 tells the browser not to reconnect.
    { method: 'GET', path: '/api/notifications/stream', reply: { status: 204 } },
    { method: 'GET', path: '/api/notifications/unread-count', reply: json(UNREAD) },
    { method: 'GET', path: '/api/notifications', reply: json(NOTIFICATION_PAGE) },
    { method: 'GET', path: '/api/auth/providers', reply: json({ providers: [], localAuthEnabled: true }) },
    { method: 'GET', path: '/api/kb', reply: json(KBS) },
    { method: 'GET', path: '/api/kb/global', reply: json(GLOBAL_KBS) },
    { method: 'GET', path: '/api/kb/catalog', reply: json([]) },
    { method: 'GET', path: new RegExp(`^/api/kb/${OWN_KB_ID}/files$`), reply: json(KB_FILES) },
    // Source lists of a topic: empty arrays (hooks/useRssFeeds, useWebSources, … all read a bare array).
    { method: 'GET', path: /^\/api\/kb\/[0-9a-f-]{36}\/(files|chats|rss|web-sources|confluence-sources|git-repos)$/, reply: json([]) },
    { method: 'GET', path: '/api/confluence/connections', reply: json([]) },
    { method: 'GET', path: /^\/api\/admin\/global-kbs\/[0-9a-f-]{36}\/editors$/, reply: json([]) },
    { method: 'GET', path: `/api/kb/${OWN_KB_ID}`, reply: json(KBS[0]) },
    { method: 'GET', path: `/api/kb/${GLOBAL_KB_ID}`, reply: json(GLOBAL_KBS[0]) },
    { method: 'GET', path: '/api/kb-categories', reply: json([]) },
    { method: 'GET', path: '/api/kb-user-order', reply: json({ my: [], shared: [] }) },
    // GET /api/chats → { chats, kept?, nextCursor } (hooks/useHistoryPages.ts).
    { method: 'GET', path: '/api/chats', reply: json({ chats: CHATS, nextCursor: null }) },
    { method: 'GET', path: `/api/chats/${CHAT_ID}`, reply: json(CHATS[0]) },
    { method: 'GET', path: `/api/chats/${CHAT_ID}/messages`, reply: json(MESSAGES) },
    { method: 'GET', path: '/api/chat-sections', reply: json([]) },
    { method: 'GET', path: '/api/library/files', reply: json({ items: LIBRARY_FILES, total: LIBRARY_FILES.length }) },
    { method: 'GET', path: '/api/library/folders', reply: json({ items: [] }) },
    { method: 'GET', path: '/api/library/sources', reply: json({ items: [] }) },
  ];
}

export interface Mock {
  /** Answers one request. */
  reply(req: MockRequest): MockReply;
  /** `METHOD /path` of every request nothing matched, once each. */
  unmocked: Set<string>;
}

export function createMock(user: User = USER): Mock {
  const entries = table(user);
  const unmocked = new Set<string>();
  return {
    unmocked,
    reply(req) {
      const hit = entries.find((e) => e.method === req.method
        && (typeof e.path === 'string' ? e.path === req.url.pathname : e.path.test(req.url.pathname)));
      if (!hit) {
        unmocked.add(`${req.method} ${req.url.pathname}`);
        return { status: 404, body: { error: 'not mocked' } };
      }
      return typeof hit.reply === 'function' ? hit.reply(req) : hit.reply;
    },
  };
}
