import { useCallback, useMemo } from 'react';
import { LEGAL_PATHS, PUBLIC_PATHS } from './legal';
import { useNavigate, useRouter, useRouterState } from '@tanstack/react-router';
import type { AppRouter } from './routes';
import { fromShortId, toShortId } from './shortId';

/** Views with no parameter of their own. */
export type PageView =
  | 'my-topics' | 'shared-topics' | 'discover' | 'files' | 'translator'
  | 'terms' | 'privacy' | 'accessibility' | 'changelog'
  | 'notifications' | 'transcription' | 'transcription-export';

/** The views of one transcript, each its own URL: the preview is the plain path, the others a segment after it. */
export type TranscriptionTab = 'preview' | 'edit' | 'export';

/** Views of one topic; the topic id is part of the URL. */
export type KbScopedView = 'kb';

/** The view the current URL names. */
export type AppRoute =
  | { view: PageView }
  /** A topic, on a new chat. */
  | { view: 'kb'; kbId: string }
  /** An existing chat; its topic is the chat's own (resolved by AuthenticatedApp). */
  | { view: 'chat'; chatId: string }
  /** One completed transcription in one of its views; the transcript id is the URL's own. */
  | { view: 'transcription-result'; transcriptId: string; tab: TranscriptionTab }
  /** A glossary invite link reached inside the running app; its token is the path's. */
  | { view: 'join-glossary'; token: string }
  | ChatCopyTarget
  /** No route matched, or a parameter is not one the page knows. */
  | { view: 'not-found' };

export type AppView = AppRoute['view'];

/**
 * A frozen chat copy (read-only). Its topic is `topicId`, not `kbId`: the copy
 * is no visit to the topic, so AuthenticatedApp must not open it.
 */
export type ChatCopyTarget =
  | { view: 'feedback-copy'; topicId: string; itemId: string }
  | { view: 'tech-report-copy'; groupId: string; reportId: string };

/** Where to go: `AppRoute` minus `not-found`. */
export type AppTarget =
  | { view: PageView }
  | { view: 'kb'; kbId: string }
  | { view: 'chat'; chatId: string }
  /** The preview when `tab` is left out. */
  | { view: 'transcription-result'; transcriptId: string; tab?: TranscriptionTab }
  | ChatCopyTarget;

export interface AppNavigateOptions {
  /** Replace the current history entry instead of adding one. */
  replace?: boolean;
  /** Keep the current URL parameters (an open `?topic=`/`?settings=`/`?admin=` dialog) — chat targets only. */
  keepSearch?: boolean;
}

export type AppNavigate = (target: AppTarget, opts?: AppNavigateOptions) => void;

/** Every route id of the tree (routes.ts), `__root__` included. */
export type AppRouteId = keyof AppRouter['routesById'];

interface LastMatch {
  /** Typed, so a case label below that names no route fails the type check. */
  routeId: AppRouteId;
  params: Record<string, string>;
}

/** The route for a short id in the path, or not-found when it names no UUID. */
function withId(segment: string, build: (uuid: string) => AppRoute): AppRoute {
  const uuid = fromShortId(segment);
  return uuid ? build(uuid) : { view: 'not-found' };
}

/** Maps the deepest matched route to the view it names; path ids are decoded to UUIDs. Pure, for tests. */
export function routeFromMatch(match: LastMatch | null): AppRoute {
  if (!match) return { view: 'not-found' };
  const { routeId, params } = match;
  switch (routeId) {
    case '/': return { view: 'my-topics' };
    case '/shared': return { view: 'shared-topics' };
    case '/discover': return { view: 'discover' };
    case '/translator': return { view: 'translator' };
    case '/join-glossary/$token': return { view: 'join-glossary', token: params.token };
    case '/notifications': return { view: 'notifications' };
    case '/transcription': return { view: 'transcription' };
    case '/transcription/export': return { view: 'transcription-export' };
    case '/transcription/$transcriptId':
    case '/transcription/$transcriptId/edit':
    case '/transcription/$transcriptId/export':
      return params.transcriptId
        ? {
          view: 'transcription-result',
          transcriptId: params.transcriptId,
          tab: routeId.endsWith('/edit') ? 'edit' : routeId.endsWith('/export') ? 'export' : 'preview',
        }
        : { view: 'not-found' };
    case '/files': return { view: 'files' };
    case '/terms': return { view: 'terms' };
    case '/privacy': return { view: 'privacy' };
    case '/accessibility': return { view: 'accessibility' };
    case '/changelog': return { view: 'changelog' };
    case '/kb/$kbId': return withId(params.kbId, (kbId) => ({ view: 'kb', kbId }));
    case '/c/$chatId': return withId(params.chatId, (chatId) => ({ view: 'chat', chatId }));
    case '/kb/$kbId/feedback/$itemId':
      return withId(params.kbId, (topicId) => ({ view: 'feedback-copy', topicId, itemId: params.itemId }));
    case '/tech-reports/$groupId/$reportId': {
      const reportId = fromShortId(params.reportId);
      return withId(params.groupId, (groupId) => (reportId ? { view: 'tech-report-copy', groupId, reportId } : { view: 'not-found' }));
    }
    // The root alone: no child route matched the path.
    case '__root__': return { view: 'not-found' };
    default: {
      const unreachable: never = routeId;
      return unreachable;
    }
  }
}

/**
 * The view the current URL names.
 *
 * Matched from `location`, not read from `matches`, and the difference is
 * load-bearing. A navigation updates the router's location in the same render
 * as the state the click set alongside it, but `matches` only one render
 * later, after the router's (async) load. Reading `matches`, a click that sets
 * `currentKb` and navigates renders once with the NEW topic and the OLD URL —
 * and the route sync in AuthenticatedApp then "restores" the old topic over
 * the new one. Matching the location synchronously keeps the two in step.
 */
export function useAppRoute(): AppRoute {
  const router = useRouter();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  return useMemo(() => routeFromPath(router, pathname), [router, pathname]);
}

/** The view a path names, matched by `router`. */
export function routeFromPath(router: Pick<ReturnType<typeof useRouter>, 'getMatchedRoutes'>, pathname: string): AppRoute {
  const [, params, found] = router.getMatchedRoutes(pathname);
  // A fuzzy match leaves the rest of the path in `**` (`/kb/<id>/admin`, the
  // retired editor): that URL names no view.
  if ((params as Record<string, string | undefined>)['**']) return routeFromMatch(null);
  return routeFromMatch(found ? { routeId: found.id as AppRouteId, params } : null);
}

/**
 * Navigation by view rather than by path, so the hooks that navigate
 * (useKnowledgeBases, useViewState) take a plain function and stay testable
 * without a router. Each case is a typed `navigate` call: a renamed route or a
 * missing parameter fails the type check here, not at runtime.
 */
export function useAppNavigate(): AppNavigate {
  const navigate = useNavigate();
  return useCallback((target: AppTarget, opts?: AppNavigateOptions) => {
    const replace = opts?.replace;
    switch (target.view) {
      case 'my-topics': void navigate({ to: '/', replace }); return;
      case 'shared-topics': void navigate({ to: '/shared', replace }); return;
      case 'discover': void navigate({ to: '/discover', replace }); return;
      case 'translator': void navigate({ to: '/translator', replace }); return;
      case 'notifications': void navigate({ to: '/notifications', replace }); return;
      case 'transcription': void navigate({ to: '/transcription', replace }); return;
      case 'transcription-export': void navigate({ to: '/transcription/export', replace }); return;
      case 'transcription-result': {
        const params = { transcriptId: target.transcriptId };
        if (target.tab === 'edit') void navigate({ to: '/transcription/$transcriptId/edit', params, replace });
        else if (target.tab === 'export') void navigate({ to: '/transcription/$transcriptId/export', params, replace });
        else void navigate({ to: '/transcription/$transcriptId', params, replace });
        return;
      }
      case 'files': void navigate({ to: '/files', replace }); return;
      case 'terms': case 'privacy': case 'accessibility': void navigate({ to: LEGAL_PATHS[target.view], replace }); return;
      case 'changelog': void navigate({ to: PUBLIC_PATHS.changelog, replace }); return;
      case 'kb': void navigate({ to: '/kb/$kbId', params: { kbId: toShortId(target.kbId) }, replace }); return;
      case 'chat':
        void navigate({ to: '/c/$chatId', params: { chatId: toShortId(target.chatId) }, replace, ...(opts?.keepSearch ? { search: true } : {}) });
        return;
      case 'feedback-copy':
        void navigate({ to: '/kb/$kbId/feedback/$itemId', params: { kbId: toShortId(target.topicId), itemId: target.itemId }, replace });
        return;
      case 'tech-report-copy':
        void navigate({ to: '/tech-reports/$groupId/$reportId', params: { groupId: toShortId(target.groupId), reportId: toShortId(target.reportId) }, replace });
        return;
      default: {
        const unreachable: never = target;
        throw new Error(`unknown view ${JSON.stringify(unreachable)}`);
      }
    }
  }, [navigate]);
}
