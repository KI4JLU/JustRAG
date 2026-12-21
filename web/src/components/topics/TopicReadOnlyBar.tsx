import { EyeOff } from 'lucide-react';
import {
  IconTile, Item, ItemContent, ItemDescription, ItemMedia, ItemTitle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * Stands in for the composer while the caller's chats on a topic are
 * read-only (kbChatReadOnly): they joined it themselves and it is not
 * published at the moment. Nothing to do here but wait, so no action.
 * `start`: no chat is open, only the topic's start page. The view reads the
 * topic again (useTopicRefresh), so the chat unlocks once it is released.
 */
export function TopicReadOnlyBar({ start = false }: { start?: boolean }) {
  const { t } = useTheme();
  return (
    <Item variant="muted" role="status">
      <ItemMedia>
        <IconTile tone="tint"><EyeOff aria-hidden="true" /></IconTile>
      </ItemMedia>
      <ItemContent>
        <ItemTitle>{t('topicReadOnlyTitle')}</ItemTitle>
        <ItemDescription className="line-clamp-none">{t(start ? 'topicReadOnlyStartHint' : 'topicReadOnlyHint')}</ItemDescription>
      </ItemContent>
    </Item>
  );
}
