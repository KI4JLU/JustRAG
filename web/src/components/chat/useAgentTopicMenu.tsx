import { useCallback, useEffect, useRef, useState } from 'react';
import { PromptInputActionMenuItem } from '@ki4jlu/design-system';
import { Library } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase } from '../../types';
import { AgentTopicPicker } from './AgentTopicPicker';

export interface AgentTopicMenuOptions {
  topics: ReadonlyMap<string, KnowledgeBase>;
  topicsStatus: 'loading' | 'loaded' | 'failed';
  /** Reads the topic list again; resolves false when that failed. */
  reloadTopics: () => Promise<boolean>;
  /** Topics the message uses already: not offered again. */
  exclude: readonly string[];
  disabled?: boolean;
  onAttach: (kbId: string) => void;
}

/**
 * The composer's „Thema anhängen": its + menu entry and the picker dialog it
 * opens. Shared by the agent chat and the search palette's composer.
 */
export function useAgentTopicMenu({ topics, topicsStatus, reloadTopics, exclude, disabled, onAttach }: AgentTopicMenuOptions) {
  const { t } = useTheme();
  const [open, setOpen] = useState(false);
  const mounted = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  // The picker lists what can be picked now: a topic withdrawn or left since the list was read drops out.
  // Until this read is back nothing can be picked; a failed one offers the retry.
  const [pickerStatus, setPickerStatus] = useState<'loading' | 'loaded' | 'failed'>('loading');
  const readPickerTopics = useCallback(() => {
    setPickerStatus('loading');
    void Promise.resolve(reloadTopics()).then(ok => { if (mounted.current) setPickerStatus(ok ? 'loaded' : 'failed'); });
  }, [reloadTopics]);
  const menuItem = (
    <PromptInputActionMenuItem disabled={disabled}
      // After the menu's own close: Radix hands focus back to the trigger first, then the dialog takes it.
      onSelect={() => setTimeout(() => { setOpen(true); readPickerTopics(); }, 0)}>
      <Library className="mr-2 size-4" aria-hidden="true" />
      <span className="flex-1">{t('agentTopic')}</span>
    </PromptInputActionMenuItem>
  );
  const picker = (
    <AgentTopicPicker topics={topics} status={topicsStatus === 'loaded' ? pickerStatus : topicsStatus} exclude={exclude}
      open={open} onOpenChange={setOpen} onSelect={id => { if (id) onAttach(id); }} retry={readPickerTopics} />
  );
  return { menuItem, picker };
}
