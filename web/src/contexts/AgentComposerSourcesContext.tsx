import { createContext, useContext } from 'react';
import type { KnowledgeBase } from '../types';

/**
 * What an agent composer outside the agent chat needs (the search palette's
 * „Atlas fragen"): which agent it writes to and the topics its + menu offers.
 * Null while no agent is available (switched off in the admin settings).
 */
export interface AgentComposerSources {
  agentId: string;
  topics: ReadonlyMap<string, KnowledgeBase>;
  topicsStatus: 'loading' | 'loaded' | 'failed';
  reloadTopics: () => Promise<boolean>;
}

const AgentComposerSourcesContext = createContext<AgentComposerSources | null>(null);

export const AgentComposerSourcesProvider = AgentComposerSourcesContext.Provider;

export function useAgentComposerSources(): AgentComposerSources | null {
  return useContext(AgentComposerSourcesContext);
}
