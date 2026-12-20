import { Info } from 'lucide-react';
import { Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase, Message } from '../../types';
import { topicReleasedSince } from '../../utils/kbAccess';

/**
 * Above the composer of a chat whose topic was offline and is released again:
 * its content may have changed since the last message. Gone with the next one.
 * `named` names the topic, for a chat with several.
 */
export function TopicReleasedNotice({ kb, messages, named = false }: { kb: KnowledgeBase | null | undefined; messages: readonly Message[]; named?: boolean }) {
  const { t } = useTheme();
  if (!topicReleasedSince(kb, messages.at(-1))) return null;
  const text = named && kb ? t('topicReleasedAgainNamed').replace('{name}', kb.name) : t('topicReleasedAgain');
  return <Alert tone="info" icon={<Info />} role="status" className="mb-3"><AlertDescription>{text}</AlertDescription></Alert>;
}
