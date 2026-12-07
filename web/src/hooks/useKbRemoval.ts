import { useCallback, useRef, useState } from 'react';
import axios from 'axios';
import type { KnowledgeBase } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useModalContext } from '../contexts/ModalContext';

export type KbRemovalOutcome = 'deleted' | 'left' | 'left-and-deleted-chats' | 'cancelled';

export function useKbRemoval() {
  const { t } = useTheme();
  const { showConfirm, showLeaveTopic } = useModalContext();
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

      const { data: { chatCount } } = await axios.get<{ chatCount: number }>(`${url}/membership/impact`);
      const availability = !isPublic ? 'private' : kb.isPublished === false ? 'staged' : 'public';
      const deleteChats = await showLeaveTopic(kb.name, availability, chatCount);
      if (deleteChats === null) return 'cancelled';

      const { data: { deletedChats } } = await axios.delete<{ deletedChats: number }>(`${url}/membership`, {
        params: { deleteChats },
      });
      return deletedChats > 0 ? 'left-and-deleted-chats' : 'left';
    } finally {
      removingRef.current = false;
      setRemoving(false);
    }
  }, [showConfirm, showLeaveTopic, t]);

  return { removeKb, removing };
}
