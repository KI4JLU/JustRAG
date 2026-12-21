import { useState } from 'react';
import { Loader2, Lock } from 'lucide-react';
import { Alert, AlertAction, AlertDescription, Button } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Above the composer of an agent chat whose topic is a published public topic
 * the caller has not joined (kbRequiresJoin): the chat goes on, `agent` only
 * cannot search or cite the topic until they join. `name` names it, for a
 * chat with several topics.
 */
export function TopicNotJoinedNotice({ agent, name, onJoin }: { agent: string; name?: string; onJoin: () => Promise<unknown> }) {
  const { t } = useTheme();
  const [joining, setJoining] = useState(false);
  const join = async () => {
    setJoining(true);
    try {
      await onJoin();
    } finally {
      setJoining(false);
    }
  };
  return (
    <Alert tone="info" layout="row" icon={<Lock />} live="polite" className="mb-3">
      <AlertDescription>{(name ? t('topicNotJoinedNamed').replace('{name}', name) : t('topicNotJoined')).replaceAll('{agent}', agent)}</AlertDescription>
      <AlertAction>
        <Button size="sm" onClick={() => void join()} disabled={joining}>
          {joining && <Loader2 className="animate-spin" aria-hidden="true" />}
          {t('joinTopic')}
        </Button>
      </AlertAction>
    </Alert>
  );
}
