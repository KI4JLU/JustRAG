import { useEffect, useState } from 'react';
import { registerLiveDrafts, takeStashedDrafts } from '../utils/composerDraftStash';
import { createComposerDraftStore } from './composerDraft';

/** The authenticated tree is keyed by user, so its store lives for one login. */
export function useSessionComposerDrafts(userId: string) {
  const [store] = useState(createComposerDraftStore);
  useEffect(() => {
    const saved = takeStashedDrafts(userId);
    if (saved) store.hydrate(saved);
    return registerLiveDrafts(userId, store.entries);
  }, [store, userId]);
  return store;
}
