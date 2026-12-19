import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import { Kbd } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAgentComposerSources, type AgentComposerSources } from '../../contexts/AgentComposerSourcesContext';
import { createComposerDraft } from '../../hooks/composerDraft';
import type { PendingAgentPrompt } from '../../hooks/pendingAgentPrompt';
import { AgentComposer } from '../chat/AgentComposer';
import type { AgentComposerSubmission } from '../chat/AgentComposerForm';
import { AgentTopicChip } from '../chat/AgentTopicChip';
import { useAgentTopicMenu } from '../chat/useAgentTopicMenu';

interface Props {
  /** The palette's text, shared with the search field: switching keeps it. */
  value: string;
  onValueChange: (next: string) => void;
  /** Enter (or the send arrow): start a new agent chat with the question, its files and topics. */
  onSend: (prompt: PendingAgentPrompt) => void;
  /** Tab: back to the search field. */
  onSearch: () => void;
}

/**
 * The search palette's second mode: the agent chat's own composer
 * (`AgentComposer`), writing a new chat's first question. Tab switches here
 * from the search field and back; Enter sends, Escape closes the palette (the
 * dialog's own Escape). Files are uploaded on send, as in the chat; the topics
 * picked here go to the new chat.
 */
export function AskAgentComposer(props: Props) {
  const sources = useAgentComposerSources();
  return sources ? <PaletteAgentComposer {...props} sources={sources} /> : null;
}

function PaletteAgentComposer({ value, onValueChange, onSend, onSearch, sources }: Props & { sources: AgentComposerSources }) {
  const { t } = useTheme();
  const [draft] = useState(() => {
    const next = createComposerDraft('palette');
    next.set(value);
    return next;
  });
  // The search field shows what was written here when Tab switches back.
  useEffect(() => draft.subscribe(() => onValueChange(draft.get())), [draft, onValueChange]);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  // Takes over the focus from the search field, the caret after the text.
  useLayoutEffect(() => {
    const field = textareaRef.current;
    if (!field) return;
    field.focus();
    field.setSelectionRange(field.value.length, field.value.length);
  }, []);
  const [topicIds, setTopicIds] = useState<readonly string[]>([]);
  const topicMenu = useAgentTopicMenu({
    topics: sources.topics, topicsStatus: sources.topicsStatus, reloadTopics: sources.reloadTopics, exclude: topicIds,
    onAttach: id => setTopicIds(prev => (prev.includes(id) ? prev : [...prev, id])),
  });
  const send = async (_event: FormEvent, submission: AgentComposerSubmission) => {
    onSend({ text: submission.text, attachments: submission.attachments, topicIds });
    return true;
  };
  return (
    // Tab goes back to the search, unless a list in the composer (the skills) took it.
    <div role="presentation" onKeyDown={(event) => {
      if (event.key !== 'Tab' || event.shiftKey || event.defaultPrevented || !(event.target instanceof HTMLTextAreaElement)) return;
      event.preventDefault();
      onSearch();
    }}>
      <AgentComposer agentId={sources.agentId} draft={draft} textareaRef={textareaRef} onSend={send} inputId="search-palette-ask-input"
        topicChips={topicIds.length ? topicIds.map(id => (
          <AgentTopicChip key={id} topic={sources.topics.get(id)} onRemove={() => setTopicIds(prev => prev.filter(other => other !== id))} />
        )) : undefined}
        menuItems={topicMenu.menuItem} />
      {topicMenu.picker}
      <p aria-hidden="true" className="mt-3 flex justify-end gap-3 px-6 text-xs text-on-surface-variant">
        <span className="inline-flex items-center gap-1.5"><Kbd>Tab</Kbd>{t('searchFooterSearch')}</span>
        <span className="inline-flex items-center gap-1.5"><Kbd>esc</Kbd>{t('searchFooterClose')}</span>
      </p>
    </div>
  );
}
