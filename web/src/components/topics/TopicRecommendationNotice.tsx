import { useState } from 'react';
import { Lightbulb, Loader2 } from 'lucide-react';
import { Alert, AlertAction, AlertDescription, Button } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Above the composer of an agent chat whose last answer recommends a public
 * topic the caller has not joined (recommend_topic, Atlas#357): `agent` may
 * search it only once they join.
 */
export function TopicRecommendationNotice({ agent, name, onJoin }: { agent: string; name: string; onJoin: () => Promise<unknown> }) {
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
    <Alert tone="info" layout="row" icon={<Lightbulb />} live="polite" className="mb-3">
      <AlertDescription>{t('topicRecommended').replaceAll('{agent}', agent).replace('{name}', name)}</AlertDescription>
      <AlertAction>
        <Button size="sm" onClick={() => void join()} disabled={joining}>
          {joining && <Loader2 className="animate-spin" aria-hidden="true" />}
          {t('joinTopic')}
        </Button>
      </AlertAction>
    </Alert>
  );
}
