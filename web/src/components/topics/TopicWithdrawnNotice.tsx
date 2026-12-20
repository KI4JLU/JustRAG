import { EyeOff } from 'lucide-react';
import { Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Above the composer of an agent chat whose topic is offline for the caller
 * (kbChatReadOnly): the chat goes on, `agent` only cannot search the topic.
 * `name` names it, for a chat with several topics.
 */
export function TopicWithdrawnNotice({ agent, name }: { agent: string; name?: string }) {
  const { t } = useTheme();
  const text = name ? t('topicWithdrawnNamed').replace('{name}', name) : t('topicWithdrawn');
  return <Alert tone="info" icon={<EyeOff />} role="status" className="mb-3"><AlertDescription>{text.replace('{agent}', agent)}</AlertDescription></Alert>;
}
