import { createContext, useContext, type ReactNode } from 'react';
import type { RssFeed, ConfluenceSource, ConfluenceConnectionInfo, ConfluenceSpace, ConfluencePage, ConfluencePageWithPath, GitRepoSource, SyncSchedule, WebSource } from '../types';
import type { useFileManagement } from '../hooks/useFileManagement';
import type { useWebTools } from '../hooks/useWebTools';

export interface KbDataContextValue {
  fileMgmt: ReturnType<typeof useFileManagement>;
  webTools: ReturnType<typeof useWebTools>;
  // RSS
  rssFeeds: RssFeed[];
  rssLoading: boolean;
  fetchRssFeeds: (kbId?: string) => void;
  addRssFeed: (url: string, syncSchedule: SyncSchedule, fetchFullText: boolean) => void;
  updateRssFeed: (feedId: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused'; fetchFullText?: boolean }) => void;
  /** Deletes without a confirm dialog — the caller has asked. */
  deleteRssFeeds: (feedIds: string[]) => Promise<void>;
  pollFeedNow: (feedId: string) => void;
  /** Feeds whose "poll now" is still running in the worker. */
  pollingFeedIds: Set<string>;
  // Confluence
  confluenceSources: ConfluenceSource[];
  confluenceConnection: ConfluenceConnectionInfo | null;
  confluenceLoading: boolean;
  fetchConfluenceSources: (kbId?: string) => void;
  fetchConfluenceConnectionInfo: () => void;
  saveConfluenceConnection: (token: string, displayName?: string) => Promise<void>;
  addConfluenceSource: (data: { connectionId: string; spaceKey: string; spaceName?: string; rootPageId?: string; rootPageTitle?: string; includeAttachments?: boolean; syncSchedule?: SyncSchedule }) => void;
  updateConfluenceSource: (sourceId: string, updates: { includeAttachments?: boolean; syncSchedule?: SyncSchedule; status?: 'active' | 'paused'; displayName?: string }) => void;
  deleteConfluenceSources: (sourceIds: string[]) => Promise<void>;
  syncConfluenceNow: (sourceId: string) => void;
  fetchConfluenceSpaces: () => Promise<ConfluenceSpace[]>;
  fetchConfluenceSpacePages: (spaceKey: string) => Promise<ConfluencePage[]>;
  fetchConfluencePageChildren: (pageId: string) => Promise<ConfluencePage[]>;
  fetchConfluenceAllSpacePages: (spaceKey: string) => Promise<ConfluencePageWithPath[]>;
  // Git Repo Sources
  gitRepoSources: GitRepoSource[];
  gitRepoLoading: boolean;
  fetchGitRepoSources: (kbId?: string) => void;
  addGitRepoSource: (data: { repoUrl: string; isPrivate: boolean; accessToken?: string; branch?: string; syncSchedule?: SyncSchedule }) => void;
  updateGitRepoSource: (sourceId: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused' }) => void;
  deleteGitRepoSources: (sourceIds: string[]) => Promise<void>;
  syncGitRepoNow: (sourceId: string) => void;
  // Web sources (crawls, fetched pages)
  webSources: WebSource[];
  updateWebSource: (sourceId: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused' }) => void;
  deleteWebSources: (sourceIds: string[]) => Promise<void>;
  syncWebSourceNow: (sourceId: string) => void;
  /** Web sources whose "sync now" is still running in the worker. */
  syncingWebSourceIds: Set<string>;
}

const KbDataContext = createContext<KbDataContextValue | null>(null);

export function KbDataProvider({ value, children }: { value: KbDataContextValue; children: ReactNode }) {
  return <KbDataContext.Provider value={value}>{children}</KbDataContext.Provider>;
}

export function useKbData(): KbDataContextValue {
  const ctx = useContext(KbDataContext);
  if (!ctx) throw new Error('useKbData must be used within KbDataProvider');
  return ctx;
}
