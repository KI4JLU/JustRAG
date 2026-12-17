import { memo, useCallback, useMemo, useState } from 'react';
import { Button, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Dialog,
  DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase } from '../../types';

interface Props {
  topics: ReadonlyMap<string, KnowledgeBase>;
  status: 'loading' | 'loaded' | 'failed';
  selected?: KnowledgeBase;
  disabled: boolean;
  onSelect: (id: string | undefined) => void;
  retry: () => void;
}

const PAGE_SIZE = 30;

const TopicOption = memo(function TopicOption({ topic, choose }: { topic: KnowledgeBase; choose: (id: string) => void }) {
  return <CommandItem value={`${topic.name} ${topic.id}`} onSelect={() => choose(topic.id)}>{topic.name}</CommandItem>;
});

export function AgentTopicPicker({ topics, status, selected, disabled, onSelect, retry }: Props) {
  const { t } = useTheme();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [limit, setLimit] = useState(PAGE_SIZE);
  const close = useCallback((next: boolean) => {
    setOpen(next);
    if (!next) { setQuery(''); setLimit(PAGE_SIZE); }
  }, []);
  const words = useMemo(() => query.toLocaleLowerCase().trim().split(/\s+/).filter(Boolean), [query]);
  const matches = useMemo(() => open ? [...topics.values()].filter(topic => {
    const label = `${topic.name} ${topic.id}`.toLocaleLowerCase();
    return words.every(word => label.includes(word));
  }) : [], [open, topics, words]);
  const noTopic = t('agentNoTopic');
  const choose = useCallback((id?: string) => { onSelect(id); close(false); }, [onSelect, close]);
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogTrigger asChild>
        <Button type="button" variant="outline" size="sm" disabled={disabled}>{selected?.name ?? t('agentTopic')}</Button>
      </DialogTrigger>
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
                {words.every(word => noTopic.toLocaleLowerCase().includes(word)) && <CommandItem onSelect={() => choose()}>{noTopic}</CommandItem>}
                {matches.slice(0, limit).map(topic => <TopicOption key={topic.id} topic={topic} choose={choose} />)}
                {matches.length > limit && <CommandItem onSelect={() => setLimit(n => n + PAGE_SIZE)}>{t('agentMoreTopics')}</CommandItem>}
              </CommandList>
            </Command>
          )}
      </DialogContent>
    </Dialog>
  );
}
