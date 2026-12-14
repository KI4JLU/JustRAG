import { describe, it, expect, vi } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useSearchNavigation } from './useSearchNavigation';
import type { KbCapabilities, KnowledgeBase } from '../types';
import { openTopicSettings } from './useTopicSettings';

vi.mock('axios');
vi.mock('./useTopicSettings', () => ({ openTopicSettings: vi.fn() }));

const kb = (capabilities?: KbCapabilities) => ({ id: 'kb-1', name: 'K', capabilities }) as KnowledgeBase;
const caps = (previewSources: boolean, downloadSources = previewSources): KbCapabilities => ({
  seeSources: true, addSources: false, previewSources, downloadSources, seeCitations: true, manageSources: false,
});

// ORACLE: backend contract (2026-10-16, preview split off 2026-11-24) — the
// source preview loads the file, which previewSources gates. A source hit
// therefore opens its topic, and the preview only where the opened topic
// grants previewSources (a backend without capabilities: always, as before).
describe('useSearchNavigation.openSource', () => {
  const run = async (opened: KnowledgeBase | null) => {
    const openKbById = vi.fn().mockResolvedValue(opened);
    const previewSource = vi.fn();
    const { result } = renderHook(() => useSearchNavigation({ openKbById, previewSource, openChatRoute: vi.fn(), currentLocation: () => '/' }));
    await act(async () => { await result.current.openSource({ id: 'f-1', name: 'a.pdf', kbId: 'kb-1' }); });
    return { openKbById, previewSource };
  };

  it('previews with previewSources even without downloadSources', async () => {
    const { previewSource } = await run(kb(caps(true, false)));
    expect(previewSource).toHaveBeenCalledWith('f-1', 'a.pdf');
  });

  it('opens the topic and previews the source with downloadSources', async () => {
    const { openKbById, previewSource } = await run(kb(caps(true)));
    expect(openKbById).toHaveBeenCalledWith('kb-1', expect.any(Function));
    expect(previewSource).toHaveBeenCalledWith('f-1', 'a.pdf');
  });

  it('opens the topic but no preview without previewSources', async () => {
    const { openKbById, previewSource } = await run(kb(caps(false)));
    expect(openKbById).toHaveBeenCalledWith('kb-1', expect.any(Function));
    expect(previewSource).not.toHaveBeenCalled();
  });

  it('previews against a backend without capabilities', async () => {
    const { previewSource } = await run(kb());
    expect(previewSource).toHaveBeenCalledWith('f-1', 'a.pdf');
  });

  it('does nothing more when the topic could not be opened', async () => {
    const { previewSource } = await run(null);
    expect(previewSource).not.toHaveBeenCalled();
  });
});

// ORACLE: useTopicSettings' contract — `?topic=` belongs to the topic's URL,
// so the settings may open only after the topic navigation happened. A topic
// that has to be fetched first (a notification for a topic not in the lists)
// must not get its settings before the fetch resolved, and none at all when
// it could not be opened.
describe('useSearchNavigation.openTopicSettingsById', () => {
  it('opens the settings only after the topic opened', async () => {
    vi.mocked(openTopicSettings).mockClear();
    let resolve!: (kb: KnowledgeBase | null) => void;
    const openKbById = vi.fn(() => new Promise<KnowledgeBase | null>((r) => { resolve = r; }));
    const { result } = renderHook(() => useSearchNavigation({ openKbById, previewSource: vi.fn(), openChatRoute: vi.fn(), currentLocation: () => '/' }));
    let done!: Promise<void>;
    act(() => { done = result.current.openTopicSettingsById('kb-1', 'feedback'); });
    expect(openKbById).toHaveBeenCalledWith('kb-1');
    expect(openTopicSettings).not.toHaveBeenCalled();
    await act(async () => { resolve(kb()); await done; });
    expect(openTopicSettings).toHaveBeenCalledWith('feedback');
  });

  it('opens no settings when the topic could not be opened', async () => {
    vi.mocked(openTopicSettings).mockClear();
    const openKbById = vi.fn().mockResolvedValue(null);
    const { result } = renderHook(() => useSearchNavigation({ openKbById, previewSource: vi.fn(), openChatRoute: vi.fn(), currentLocation: () => '/' }));
    await act(async () => { await result.current.openTopicSettingsById('kb-1', 'feedback'); });
    expect(openTopicSettings).not.toHaveBeenCalled();
  });
});

// ORACLE: the last thing the user chose stays open (Atlas#262). A topic open
// is a network round trip, so the user can pick something else meanwhile; a
// late response must not select the topic, navigate to it or open its preview.
describe('useSearchNavigation: a late hit does not override a newer pick', () => {
  const deferred = <T,>() => {
    let resolve!: (v: T) => void;
    const promise = new Promise<T>(r => { resolve = r; });
    return { promise, resolve };
  };

  // openKbById as useKnowledgeBases implements it: it selects the topic only
  // while the caller's isCurrent still holds.
  const setup = () => {
    let location = '/c/old';
    const topic = deferred<KnowledgeBase>();
    const selected = vi.fn();
    const openKbById = vi.fn(async (_id: string, isCurrent?: () => boolean) => {
      const opened = await topic.promise;
      if (isCurrent && !isCurrent()) return null;
      selected(opened.id);
      return opened;
    });
    const previewSource = vi.fn();
    const openChatRoute = vi.fn();
    const { result } = renderHook(() => useSearchNavigation({
      openKbById, previewSource, openChatRoute, currentLocation: () => location,
    }));
    return { result, topic, selected, previewSource, openChatRoute, go: (to: string) => { location = to; } };
  };

  it('drops a slow source hit when the user picked a sidebar chat meanwhile', async () => {
    const { result, topic, selected, previewSource, go } = setup();
    let done!: Promise<void>;
    act(() => { done = result.current.openSource({ id: 'f-1', name: 'a.pdf', kbId: 'kb-1' }); });
    go('/c/b');
    await act(async () => { topic.resolve(kb(caps(true))); await done; });
    expect(selected).not.toHaveBeenCalled();
    expect(previewSource).not.toHaveBeenCalled();
  });

  it('drops a slow topic hit when the URL changed meanwhile', async () => {
    const { result, topic, selected, go } = setup();
    act(() => { result.current.openTopic('kb-1'); });
    go('/c/b');
    await act(async () => { topic.resolve(kb()); await topic.promise; });
    expect(selected).not.toHaveBeenCalled();
  });

  it('drops the older of two hits and keeps the newer', async () => {
    const { result, topic, selected } = setup();
    let first!: Promise<void>;
    act(() => { first = result.current.openSource({ id: 'f-1', name: 'a.pdf', kbId: 'kb-1' }); });
    act(() => { result.current.openTopic('kb-2'); });
    await act(async () => { topic.resolve(kb()); await first; });
    // Only the newest pick selects (the mock resolves both with the same topic).
    expect(selected).toHaveBeenCalledTimes(1);
  });

  it('drops a slow hit when a chat hit was opened after it', async () => {
    const { result, topic, selected, openChatRoute } = setup();
    let done!: Promise<void>;
    act(() => { done = result.current.openSource({ id: 'f-1', name: 'a.pdf', kbId: 'kb-1' }); });
    act(() => { result.current.openChat({ chatId: 'c-9', kbId: 'kb-1', title: 'T', type: 'chat', timestamp: '2026-12-01T00:00:00Z' }); });
    await act(async () => { topic.resolve(kb()); await done; });
    expect(openChatRoute).toHaveBeenCalledTimes(1);
    expect(selected).not.toHaveBeenCalled();
  });

  it('still selects and previews when nothing else was picked', async () => {
    const { result, topic, selected, previewSource } = setup();
    let done!: Promise<void>;
    act(() => { done = result.current.openSource({ id: 'f-1', name: 'a.pdf', kbId: 'kb-1' }); });
    await act(async () => { topic.resolve(kb(caps(true))); await done; });
    expect(selected).toHaveBeenCalledWith('kb-1');
    expect(previewSource).toHaveBeenCalledWith('f-1', 'a.pdf');
  });
});
