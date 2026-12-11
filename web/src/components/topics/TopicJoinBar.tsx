import { useState } from 'react';
import { Loader2, Lock } from 'lucide-react';
import {
  Button, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

interface TopicJoinBarProps {
  onJoin: () => Promise<unknown>;
  /** In a chat of a topic the person left: they join again. */
  rejoin?: boolean;
}

export function TopicJoinBar({ onJoin, rejoin = false }: TopicJoinBarProps) {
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
    <Item variant="muted">
      <ItemMedia>
        <IconTile tone="tint"><Lock aria-hidden="true" /></IconTile>
      </ItemMedia>
      <ItemContent>
        <ItemTitle>{t(rejoin ? 'topicRejoinPrompt' : 'topicJoinPrompt')}</ItemTitle>
        <ItemDescription className="line-clamp-none">{t('topicJoinHint')}</ItemDescription>
      </ItemContent>
      <ItemActions>
        <Button onClick={() => void join()} disabled={joining}>
          {joining && <Loader2 className="animate-spin" aria-hidden="true" />}
          {t('joinTopic')}
        </Button>
      </ItemActions>
    </Item>
  );
}
