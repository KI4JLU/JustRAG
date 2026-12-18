import { EyeOff } from 'lucide-react';
import { Notice } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Above the composer of an agent chat whose topic is offline for the caller
 * (kbChatReadOnly): the chat goes on, `agent` only cannot search the topic.
 */
export function TopicWithdrawnNotice({ agent }: { agent: string }) {
  const { t } = useTheme();
  return <Notice tone="info" icon={<EyeOff />} role="status" className="mb-3">{t('topicWithdrawn').replace('{agent}', agent)}</Notice>;
}
