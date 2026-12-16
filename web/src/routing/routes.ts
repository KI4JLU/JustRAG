import { LEGAL_PATHS, PUBLIC_PATHS } from './legal';
import { createRootRoute, createRoute, createRouter, type RouteComponent, type RouterHistory } from '@tanstack/react-router';

/* The app's URL schema (TanStack Router, code-based route tree).
 *
 * The routes carry no components of their own. The root route renders the
 * whole app shell (`AppRoot`: providers, then the login screen or the
 * authenticated app), and the authenticated app reads the matched route
 * through `useAppRoute` (navigation.ts) to pick the view it renders. That
 * keeps every view inside the one component that owns the shared state the
 * views need (current topic, chat, files, sources), exactly as before the
 * router; what changed is that the URL, not a `useState`, says which view is
 * open, so a reload, a deep link and the browser's back/forward all land on
 * the right one.
 *
 * Paths are flat children of the root on purpose: no view nests inside
 * another's layout, and a flat list reads as the URL table it is. Ids in
 * paths are short (routing/shortId.ts): `/kb/0N3v1G7NSaWn5C8vH_g8gQ`, not the
 * 36-character UUID.
 */
function buildRouteTree(rootComponent: RouteComponent) {
  // Unmatched paths render nothing here: the authenticated app sees the
  // `not-found` route and replaces the URL with the overview, the login
  // screen ignores the path.
  const rootRoute = createRootRoute({ component: rootComponent, notFoundComponent: () => null });
  // One const per route: created inline inside `addChildren([...])`, a
  // route's `getParentRoute` makes its type circular and TypeScript widens
  // the whole tree, which silently turns every typed `navigate` into an
  // untyped one.
  const myTopics = createRoute({ getParentRoute: () => rootRoute, path: '/' });
  const sharedTopics = createRoute({ getParentRoute: () => rootRoute, path: '/shared' });
  const discover = createRoute({ getParentRoute: () => rootRoute, path: '/discover' });
  // The translation extension (only while it is switched on).
  const translator = createRoute({ getParentRoute: () => rootRoute, path: '/translator' });
  // A glossary invite link. The path is captured before the router starts (hooks/useJoinLink.ts)
  // like a knowledge base's /join/<token>; the route keeps it from being an unknown path when it
  // is reached inside the running app.
  const joinGlossary = createRoute({ getParentRoute: () => rootRoute, path: '/join-glossary/$token' });
  // „Benachrichtigungen": every notification, the bell's popover shows five.
  const notifications = createRoute({ getParentRoute: () => rootRoute, path: '/notifications' });
  // „Transkription": audio files to text (only while the extension is switched on).
  const transcription = createRoute({ getParentRoute: () => rootRoute, path: '/transcription' });
  // „Export" before there is a transcript: the export on an example. A fixed segment, so it is matched before a transcript's id.
  const transcriptionSampleExport = createRoute({ getParentRoute: () => rootRoute, path: '/transcription/export' });
  // One finished transcript (a group of files): its joined text and audio.
  const transcriptionResult = createRoute({ getParentRoute: () => rootRoute, path: '/transcription/$transcriptId' });
  // Its other views (Atlas proposal): the editor, and the export with the summary. The plain path is the preview.
  const transcriptionEdit = createRoute({ getParentRoute: () => rootRoute, path: '/transcription/$transcriptId/edit' });
  const transcriptionExport = createRoute({ getParentRoute: () => rootRoute, path: '/transcription/$transcriptId/export' });
  const files = createRoute({ getParentRoute: () => rootRoute, path: '/files' });
  const terms = createRoute({ getParentRoute: () => rootRoute, path: LEGAL_PATHS.terms });
  const privacy = createRoute({ getParentRoute: () => rootRoute, path: LEGAL_PATHS.privacy });
  const accessibility = createRoute({ getParentRoute: () => rootRoute, path: LEGAL_PATHS.accessibility });
  // „Neuigkeiten": what each release brought, public like the legal pages.
  const changelog = createRoute({ getParentRoute: () => rootRoute, path: PUBLIC_PATHS.changelog });
  const kb = createRoute({ getParentRoute: () => rootRoute, path: '/kb/$kbId' });
  // A chat by its id alone: the chat knows its topic (GET /api/chats/{id}).
  const chat = createRoute({ getParentRoute: () => rootRoute, path: '/c/$chatId' });
  // A frozen chat copy, read-only: one sent with a topic's feedback (topic
  // admins), or with a technical report (system admins).
  const feedbackCopy = createRoute({ getParentRoute: () => rootRoute, path: '/kb/$kbId/feedback/$itemId' });
  const techReportCopy = createRoute({ getParentRoute: () => rootRoute, path: '/tech-reports/$groupId/$reportId' });

  return rootRoute.addChildren([
    myTopics, sharedTopics, discover, files, translator, joinGlossary, terms, privacy, accessibility,
    changelog, kb, chat, notifications, transcription, transcriptionSampleExport, transcriptionResult, transcriptionEdit, transcriptionExport,
    feedbackCopy, techReportCopy,
  ]);
}

interface CreateAppRouterOptions {
  /** What the root route renders — the app shell in production, the unit under test in tests. */
  rootComponent: RouteComponent;
  /** Defaults to the browser history; tests may pass a memory history. */
  history?: RouterHistory;
}

export function createAppRouter({ rootComponent, history }: CreateAppRouterOptions) {
  return createRouter({
    routeTree: buildRouteTree(rootComponent),
    ...(history ? { history } : {}),
  });
}

export type AppRouter = ReturnType<typeof createAppRouter>;

declare module '@tanstack/react-router' {
  interface Register {
    router: AppRouter;
  }
}
