import { describe, it, expect } from 'vitest';
import { createMemoryHistory } from '@tanstack/react-router';
import { createAppRouter } from './routes';
import { routeFromMatch, routeFromPath } from './navigation';
import { toShortId } from './shortId';

const KB = 'd0ddefd4-6ccd-49a5-a7f0-2f1eba3c8141';
const CHAT = 'bfe5f9d2-dba3-4d0f-af2d-f55fde1f33a8';

// Oracle: the route table in routes.ts, read by hand.
describe('routeFromMatch', () => {
  it('maps each page route to its view', () => {
    expect(routeFromMatch({ routeId: '/', params: {} })).toEqual({ view: 'my-topics' });
    expect(routeFromMatch({ routeId: '/shared', params: {} })).toEqual({ view: 'shared-topics' });
    expect(routeFromMatch({ routeId: '/discover', params: {} })).toEqual({ view: 'discover' });
    expect(routeFromMatch({ routeId: '/transcription', params: {} })).toEqual({ view: 'transcription' });
    expect(routeFromMatch({ routeId: '/transcription/$transcriptId', params: { transcriptId: 'group-1' } })).toEqual({ view: 'transcription-result', transcriptId: 'group-1', tab: 'preview' });
    expect(routeFromMatch({ routeId: '/transcription/$transcriptId/edit', params: { transcriptId: 'group-1' } })).toEqual({ view: 'transcription-result', transcriptId: 'group-1', tab: 'edit' });
    expect(routeFromMatch({ routeId: '/transcription/$transcriptId/export', params: { transcriptId: 'group-1' } })).toEqual({ view: 'transcription-result', transcriptId: 'group-1', tab: 'export' });
    expect(routeFromMatch({ routeId: '/privacy', params: {} })).toEqual({ view: 'privacy' });
    expect(routeFromMatch({ routeId: '/translator', params: {} })).toEqual({ view: 'translator' });
  });

  it('carries the token of a glossary invite link', () => {
    expect(routeFromMatch({ routeId: '/join-glossary/$token', params: { token: 'AbCdEf0123456789AbCdEf0123456789AbCdEf012' } }))
      .toEqual({ view: 'join-glossary', token: 'AbCdEf0123456789AbCdEf0123456789AbCdEf012' });
  });

  it('decodes the short ids in topic and chat paths to UUIDs', () => {
    expect(routeFromMatch({ routeId: '/kb/$kbId', params: { kbId: toShortId(KB) } })).toEqual({ view: 'kb', kbId: KB });
    expect(routeFromMatch({ routeId: '/c/$chatId', params: { chatId: toShortId(CHAT) } })).toEqual({ view: 'chat', chatId: CHAT });
  });

  it('also takes a full UUID written into the URL by hand', () => {
    expect(routeFromMatch({ routeId: '/c/$chatId', params: { chatId: CHAT } })).toEqual({ view: 'chat', chatId: CHAT });
  });

  it('treats an id that is neither as not found', () => {
    expect(routeFromMatch({ routeId: '/kb/$kbId', params: { kbId: 'kb-1' } })).toEqual({ view: 'not-found' });
    expect(routeFromMatch({ routeId: '/c/$chatId', params: { chatId: 'x' } })).toEqual({ view: 'not-found' });
  });

  it('opens a chat copy by its path, never as a visit to the topic', () => {
    const router = createAppRouter({ rootComponent: () => null, history: createMemoryHistory() });
    expect(routeFromPath(router, `/kb/${toShortId(KB)}/feedback/a:${CHAT}`))
      .toEqual({ view: 'feedback-copy', topicId: KB, itemId: `a:${CHAT}` });
    expect(routeFromPath(router, `/tech-reports/${toShortId(KB)}/${toShortId(CHAT)}`))
      .toEqual({ view: 'tech-report-copy', groupId: KB, reportId: CHAT });
    expect(routeFromPath(router, `/tech-reports/${toShortId(KB)}/x`)).toEqual({ view: 'not-found' });
  });

  it('treats the bare root and no match as not found', () => {
    expect(routeFromMatch({ routeId: '__root__', params: {} })).toEqual({ view: 'not-found' });
    expect(routeFromMatch(null)).toEqual({ view: 'not-found' });
  });
});

// Oracle: the URLs the extension is reached by — /translator for the page, /join-glossary/<token>
// for a glossary invite link (docs/api-contracts/translator.md "Invite links").
describe('the translation routes', () => {
  const router = createAppRouter({ rootComponent: () => null, history: createMemoryHistory({ initialEntries: ['/'] }) });
  const match = (path: string) => routeFromPath(router, path);

  it('matches the page', () => {
    expect(match('/translator')).toEqual({ view: 'translator' });
  });

  // Oracle: docs/ui-views.md — `/transcription/export` is the export on an example, a fixed path
  // matched before a transcript's id; a transcript's own export keeps its id in front.
  it('matches the example export before a transcript of that name', () => {
    expect(match('/transcription/export')).toEqual({ view: 'transcription-export' });
    expect(match('/transcription/group-1/export')).toEqual({ view: 'transcription-result', transcriptId: 'group-1', tab: 'export' });
  });

  it('matches a glossary invite link and hands over its token', () => {
    expect(match('/join-glossary/AbCdEf0123456789AbCdEf0123456789AbCdEf012'))
      .toEqual({ view: 'join-glossary', token: 'AbCdEf0123456789AbCdEf0123456789AbCdEf012' });
  });

  // Oracle: the retired full-page editor /kb/<id>/admin is gone (docs/ui-views.md); an old link is an unknown path.
  it('treats a topic URL with a trailing segment as unknown', () => {
    expect(match('/kb/AbCdEf0123456789AbCdEf/admin')).toEqual({ view: 'not-found' });
    expect(match('/kb/AbCdEf0123456789AbCdEf')).toMatchObject({ view: 'kb' });
  });

  it('keeps a topic link’s path an unknown one: that kind is captured before the router starts', () => {
    expect(match('/join/AbCdEf0123456789AbCdEf0123456789AbCdEf012')).toEqual({ view: 'not-found' });
  });
});
