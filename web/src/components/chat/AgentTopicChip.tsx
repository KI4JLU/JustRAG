import { Library } from 'lucide-react';
import { AttachmentChip } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase } from '../../types';

/**
 * A topic attached to an agent chat, in the composer next to its files
 * (Atlas#357). Removing it stops using the topic: the chat keeps it under
 * resources.
 */
export function AgentTopicChip({ topic, onRemove }: { topic: KnowledgeBase | undefined; onRemove: () => void }) {
  const { t } = useTheme();
  const name = topic?.name ?? t('agentTopicUnknown');
  return <AttachmentChip className="shrink-0" filename={name} icon={<Library aria-hidden="true" />}
    preview={<>
      <p className="m-0 font-medium text-on-surface">{name}</p>
      {topic?.description && <p className="m-0 mt-1 text-on-surface-variant">{topic.description}</p>}
    </>}
    onRemove={onRemove} removeLabel={t('agentTopicStopNamed').replace('{name}', name)} />;
}
