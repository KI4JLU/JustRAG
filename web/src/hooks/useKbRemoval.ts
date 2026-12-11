import { useCallback, useRef, useState } from 'react';
import axios from 'axios';
import type { KnowledgeBase } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useModalContext } from '../contexts/ModalContext';
import { useAuth } from '../contexts/AuthContext';

/** `left-hidden`: left with the chats kept, and the topic is out of the
 *  caller's sight (private or staged) — the history no longer lists them. */
export type KbRemovalOutcome = 'deleted' | 'left' | 'left-hidden' | 'left-and-deleted-chats' | 'cancelled';

interface MembershipImpact {
  chatCount: number;
  /** Whether POST /leave may keep the chats (a published public topic). */
  canKeepChats?: boolean;
}

export function useKbRemoval() {
  const { t } = useTheme();
  const { showConfirm, showLeaveTopic } = useModalContext();
  const { user } = useAuth();
  const systemRole = user?.role;
  const [removing, setRemoving] = useState(false);
  const removingRef = useRef(false);

  const removeKb = useCallback(async (kb: KnowledgeBase): Promise<KbRemovalOutcome> => {
    if (removingRef.current) return 'cancelled';
    removingRef.current = true;
    setRemoving(true);
    try {
      const url = `${API_BASE_URL}/api/kb/${encodeURIComponent(kb.id)}`;
      const isPublic = kb.visibility === 'public' || kb.isGlobal === true;
      if (!isPublic && kb.myRole === 'owner') {
        const confirmed = await showConfirm(t('confirmDeleteKB'), undefined, { tone: 'destructive', confirmLabel: t('delete') });
        if (!confirmed) return 'cancelled';
        await axios.delete(url);
        return 'deleted';
      }

      const { data: impact } = await axios.get<MembershipImpact>(`${url}/membership/impact`);
      const chatCount = impact.chatCount;
      // Only a published public topic stays readable after leaving, so only
      // there may the chats stay; the server refuses keeping them elsewhere
      // (409 kb_leave_keep_unavailable). Missing means an older server: no.
      const canKeepChats = impact.canKeepChats === true;
      const availability = !isPublic ? 'private' : kb.isPublished === false ? 'staged' : 'public';
      const choice = await showLeaveTopic(kb.name, availability, chatCount, canKeepChats);
      if (choice === null) return 'cancelled';
      const deleteChats = choice || !canKeepChats;

      /* Keeping the chats goes through POST /leave, which a server that
         predates it refuses: its DELETE /membership would delete them.
         Deleting them keeps using DELETE /membership, which every server
         answers the same way. */
      const { data: { deletedChats } } = deleteChats
        ? await axios.delete<{ deletedChats: number }>(`${url}/membership`)
        : await axios.post<{ deletedChats: number }>(`${url}/leave`, { deleteChats: false });
      if (deletedChats > 0) return 'left-and-deleted-chats';
      // Mirrors kbaccess.EffectiveRole without the membership row: a
      // published public topic stays readable, a staged one for system
      // admins, anything for a superadmin.
      const keepsSight = availability === 'public' || systemRole === 'superadmin'
        || (availability === 'staged' && systemRole === 'admin');
      return keepsSight ? 'left' : 'left-hidden';
    } finally {
      removingRef.current = false;
      setRemoving(false);
    }
  }, [showConfirm, showLeaveTopic, t, systemRole]);

  return { removeKb, removing };
}
