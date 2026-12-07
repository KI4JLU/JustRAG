import { memo, useCallback, useState } from 'react';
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

const TopicOption = memo(function TopicOption({ topic, choose }: { topic: KnowledgeBase; choose: (id: string) => void }) {
  return <CommandItem value={`${topic.name} ${topic.id}`} onSelect={() => choose(topic.id)}>{topic.name}</CommandItem>;
});

export function AgentTopicPicker({ topics, status, selected, disabled, onSelect, retry }: Props) {
  const { t } = useTheme();
  const [open, setOpen] = useState(false);
  const choose = useCallback((id?: string) => { onSelect(id); setOpen(false); }, [onSelect]);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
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
            <Command>
              <CommandInput aria-label={t('filesPickTopic')} placeholder={t('filesPickTopic')} />
              <CommandList>
                <CommandEmpty>{t('filesNoTopicMatch')}</CommandEmpty>
                <CommandItem onSelect={() => choose()}>{t('agentNoTopic')}</CommandItem>
                {Array.from(topics.values(), topic => <TopicOption key={topic.id} topic={topic} choose={choose} />)}
              </CommandList>
            </Command>
          )}
      </DialogContent>
    </Dialog>
  );
}
