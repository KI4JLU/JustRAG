import { describe, it, expect } from 'vitest';
import type { RssFeed, WebSource } from '../../types';
import { displayedRssFeed, displayedWebSource } from './sourceDetails';

const feed = (status: RssFeed['status']): RssFeed => ({
  id: 'f1', kbId: 'kb-1', url: 'https://x/feed', title: 'Feed', syncSchedule: 'manual', nextSyncAt: null,
  status, errorMessage: null, consecutiveFailures: 0, lastPolledAt: null, itemCount: 0, fetchFullText: false,
  createdAt: '2026-12-04T00:00:00Z',
});

describe('displayedRssFeed', () => {
  it('reads "syncing" while a poll is in flight, for the hover card and the dialog alike', () => {
    expect(displayedRssFeed(feed('active'), true).status).toBe('syncing');
  });
  it('leaves the backend status alone otherwise, and a paused or failed feed as it is', () => {
    expect(displayedRssFeed(feed('active'), false).status).toBe('active');
    expect(displayedRssFeed(feed('paused'), true).status).toBe('paused');
    expect(displayedRssFeed(feed('error'), true).status).toBe('error');
  });
});

describe('displayedWebSource', () => {
  const web = (status: WebSource['status']): WebSource => ({
    id: 'w1', kbId: 'kb-1', kind: 'crawl', url: 'https://x/', syncSchedule: 'manual', status,
    lastSyncedAt: null, nextSyncAt: null, createdAt: '2026-12-04T00:00:00Z', pageCount: 0,
  });
  it('reads "syncing" while a sync the client started is in flight, and only for an active source', () => {
    expect(displayedWebSource(web('active'), true).status).toBe('syncing');
    expect(displayedWebSource(web('active'), false).status).toBe('active');
    expect(displayedWebSource(web('paused'), true).status).toBe('paused');
    expect(displayedWebSource(web('error'), true).status).toBe('error');
  });
});
