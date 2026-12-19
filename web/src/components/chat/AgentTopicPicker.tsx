import { memo, useCallback, useMemo, useState } from 'react';
import { Button, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Dialog,
  DialogContent, DialogDescription, DialogHeader, DialogTitle, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase } from '../../types';
import { kbChatReadOnly, kbRequiresJoin } from '../../utils/kbAccess';

interface Props {
  topics: ReadonlyMap<string, KnowledgeBase>;
  status: 'loading' | 'loaded' | 'failed';
  /** Opened from the composer's + menu (AgentComposerForm). */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSelect: (id: string | undefined) => void;
  retry: () => void;
  /** Topics the chat uses already: not offered again. */
  exclude?: readonly string[];
}

const PAGE_SIZE = 30;

const TopicOption = memo(function TopicOption({ topic, choose }: { topic: KnowledgeBase; choose: (id: string) => void }) {
  return <CommandItem value={`${topic.name} ${topic.id}`} onSelect={() => choose(topic.id)}>{topic.name}</CommandItem>;
});

export function AgentTopicPicker({ topics, status, open, onOpenChange, onSelect, retry, exclude = [] }: Props) {
  const { t } = useTheme();
  const [query, setQuery] = useState('');
  const [limit, setLimit] = useState(PAGE_SIZE);
  const close = useCallback((next: boolean) => {
    onOpenChange(next);
    if (!next) { setQuery(''); setLimit(PAGE_SIZE); }
  }, [onOpenChange]);
  const words = useMemo(() => query.toLocaleLowerCase().trim().split(/\s+/).filter(Boolean), [query]);
  const matches = useMemo(() => open ? [...topics.values()].filter(topic => {
    // Offered are topics the agent can search now (a public one the user has not joined is joined first).
    if (kbChatReadOnly(topic) || kbRequiresJoin(topic) || exclude.includes(topic.id)) return false;
    const label = `${topic.name} ${topic.id}`.toLocaleLowerCase();
    return words.every(word => label.includes(word));
  }) : [], [open, topics, words, exclude]);
  const choose = useCallback((id?: string) => { onSelect(id); close(false); }, [onSelect, close]);
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent closeLabel={t('close')}>
        <DialogHeader>
          <DialogTitle>{t('agentTopic')}</DialogTitle>
          <DialogDescription>{t('agentTopicHint')}</DialogDescription>
        </DialogHeader>
        {status === 'loading' ? <Skeleton aria-label={t('loading')} className="h-10" /> :
          status === 'failed' ? <Button onClick={retry}>{t('topicsLoadRetry')}</Button> : (
            <Command label={t('filesPickTopic')} shouldFilter={false}>
              <CommandInput value={query} onValueChange={value => { setQuery(value); setLimit(PAGE_SIZE); }} placeholder={t('filesPickTopic')} />
              <CommandList>
                <CommandEmpty>{t('filesNoTopicMatch')}</CommandEmpty>
                {matches.slice(0, limit).map(topic => <TopicOption key={topic.id} topic={topic} choose={choose} />)}
                {matches.length > limit && <CommandItem onSelect={() => setLimit(n => n + PAGE_SIZE)}>{t('agentMoreTopics')}</CommandItem>}
              </CommandList>
            </Command>
          )}
      </DialogContent>
    </Dialog>
  );
}
