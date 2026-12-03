import { useEffect, useRef } from 'react';
import { ChatStage, ChatStageColumn, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useChatWidth } from '../../hooks/useChatSuggestionPrefs';

/** Stays mounted across topic providers, including the first deep-link lookup. */
export function ChatLoadingStatus({ loading }: { loading: boolean }) {
  const { t } = useTheme();
  const region = useRef<HTMLSpanElement>(null);
  const message = loading ? t('chatLoadingMessages') : '';
  useEffect(() => {
    // Prime the live region before changing its text, even on a deep link.
    if (region.current) region.current.textContent = message;
  }, [message]);
  return <span ref={region} role="status" className="sr-only" />;
}

export function ChatTranscriptSkeleton() {
  return (
    <ChatStageColumn className="transcript" aria-hidden="true" data-testid="chat-transcript-loading">
      <div className="transcript-row">
        <Skeleton className="ml-auto h-12 w-2/5 rounded-2xl" />
      </div>
      <div className="transcript-row gap-2">
        <Skeleton className="h-4 w-4/5" />
        <Skeleton className="h-4 w-3/4" />
        <Skeleton className="h-4 w-1/2" />
      </div>
    </ChatStageColumn>
  );
}

/** Before the topic providers can mount, use the same transcript column. */
export function ChatLoadingStage() {
  const { t } = useTheme();
  const [width] = useChatWidth();
  return (
    <ChatStage aria-busy="true" width={width} composer={<Skeleton className="h-14 w-full rounded-full" />} footer={t('chatFooter')}>
      <ChatTranscriptSkeleton />
    </ChatStage>
  );
}
