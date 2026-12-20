import { EyeOff } from 'lucide-react';
import { Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Above the composer of an agent chat whose topic is offline for the caller
 * (kbChatReadOnly): the chat goes on, `agent` only cannot search the topic.
 */
export function TopicWithdrawnNotice({ agent }: { agent: string }) {
  const { t } = useTheme();
  return <Alert tone="info" icon={<EyeOff />} role="status" className="mb-3"><AlertDescription>{t('topicWithdrawn').replace('{agent}', agent)}</AlertDescription></Alert>;
}
