import { forwardRef, useCallback, useEffect, useLayoutEffect, useRef, useState, type ForwardedRef, type ReactNode } from 'react';
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxFooter,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxLoading,
  ComboboxSeparator,
  Kbd,
  KbdGroup,
} from '@ki4jlu/design-system';
import { BookOpen, Compass, FileText, Globe, MessageSquare, Search, TextQuote } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { SEARCH_MIN_QUERY_CHARS, isSearchableQuery, useGlobalSearch } from '../../hooks/useGlobalSearch';
import { splitSnippet } from '../../utils/searchSnippet';
import { IS_APPLE, SEARCH_KEYSHORTCUT, isSearchShortcut } from '../../utils/searchShortcut';
import { AskAgentComposer } from './AskAgentComposer';
import type { PendingAgentPrompt } from '../../hooks/pendingAgentPrompt';
import type { SearchChatHit, SearchMessageHit, SearchSourceHit, SearchTopicHit } from '../../types';

/* ---------------------------------------------------------------------------
 * The shell header's global search (card KI-837): topics, sources, chats and
 * chat-content hits in one grouped dropdown under the field.
 *
 * BUILT ON THE DS `Combobox` (design-system 0.44.0, KI-839), in its server
 * mode: `shouldFilter={false}` because `GET /api/search` already filtered, and
 * everything the component leaves to the consumer is done here or in
 * `useGlobalSearch` — the one debounce, the minimum length (through the
 * controlled `open`), the loading / empty states and dropping stale answers.
 * No listbox, highlight or keyboard handling is written here; cmdk + Radix own
 * all of that, including `role="combobox"`, `aria-expanded`,
 * `aria-activedescendant`, ↑/↓, Enter and Escape.
 *
 * WHAT IT DOES NOT OWN. The query text and the navigation. The text is a
 * prop because it has to survive the chrome being rebuilt (the Discover row
 * swaps the whole view branch — see `KbSearchContext`), and every `onOpen…`
 * is a prop so this component knows nothing about views, hooks or ordering:
 * `useSearchNavigation` does the sequencing. That keeps it reusable as-is for
 * the topic search through `scopeKbId`.
 *
 * STRINGS. Every label goes through `t()`, including the ones the DS would
 * otherwise default to in German (`ComboboxList`'s and `ComboboxLoading`'s
 * accessible names).
 * ------------------------------------------------------------------------- */

/* Width: the DS owns it. Field and list are one panel; in `AppShellLayout`'s
   `search` slot the field is 24rem closed and widens to a 40rem palette while
   open (capped by the bar), as an overlay, so the bar does not reflow. */

/** One row of the list shown while the field is empty. */
export interface SearchDefaultItem {
  /** Unique across all default groups (cmdk keys the option by it). */
  id: string;
  label: string;
  icon: ReactNode;
  onSelect: () => void;
}

export interface SearchDefaultGroup {
  heading: string;
  items: SearchDefaultItem[];
}

export interface GlobalSearchProps {
  /** The field text. Held by the caller so it survives a remount. */
  query: string;
  onQueryChange: (next: string) => void;
  /**
   * Restrict every group to one topic (the topic search). The
   * Topics group is then omitted, and a „search all topics" row at the end of
   * the list repeats the same text without the scope — for the current query
   * only: typing again, or reopening the list, searches scoped again.
   */
  scopeKbId?: string;
  /** The scoped topic's name, for the field's accessible name and placeholder. */
  scopeLabel?: string;
  onOpenTopic: (hit: SearchTopicHit) => void;
  onOpenSource: (hit: SearchSourceHit) => void;
  /**
   * Whether a source hit can be opened by this caller. A hit it rejects is not
   * listed at all — a row that opens nothing is not offered. Omitted → every
   * source hit is listed.
   */
  canOpenSource?: (hit: SearchSourceHit) => boolean;
  onOpenChat: (hit: SearchChatHit) => void;
  onOpenMessage: (hit: SearchMessageHit) => void;
  /**
   * The Topics group's last row, „show all matching topics in Discover".
   * Omitted → no row (a scoped search has no catalog to hand over to).
   */
  onShowAllTopics?: (query: string) => void;
  /**
   * What the list offers while the field is EMPTY — navigation, actions,
   * recent items — the command-palette pattern: focusing the empty field
   * (click, Tab or ⌘K) opens the list on these. Typing replaces them with
   * search results. Omitted or all-empty → the empty field opens nothing.
   */
  defaultGroups?: SearchDefaultGroup[];
  /**
   * The list was dismissed — Escape, a click outside, or a row was opened.
   * The palette the field sits in closes on it (`SearchPalette`). Not called
   * for the widen row, which keeps the list open.
   */
  onClose?: () => void;
  /**
   * Offers the agent: Tab switches the field to a chat composer holding the
   * same text (and Tab back), and Enter there starts a new chat with it.
   * Omitted → Tab leaves the field as usual.
   */
  onAskAgent?: (prompt: PendingAgentPrompt) => void;
}

/** Writes the field element to both the internal and the caller's ref. */
function assignRef<T>(ref: ForwardedRef<T>, el: T | null) {
  if (typeof ref === 'function') ref(el);
  else if (ref) ref.current = el;
}

/** A snippet's highlight runs as text nodes inside `<mark>` — never markup. */
function Snippet({ text }: { text: string }) {
  return (
    <>
      {splitSnippet(text).map((part, i) =>
        part.highlight ? (
          <mark key={i} className="rounded-sm bg-primary-container text-on-primary-container">
            {part.text}
          </mark>
        ) : (
          <span key={i}>{part.text}</span>
        ),
      )}
    </>
  );
}

/** Name on top, one muted line under it. Layout lives on the span, not the DS item. */
function HitText({ primary, secondary }: { primary: ReactNode; secondary?: ReactNode }) {
  return (
    <span className="flex min-w-0 flex-1 flex-col">
      <span className="truncate">{primary}</span>
      {secondary ? <span className="truncate text-xs text-on-surface-variant">{secondary}</span> : null}
    </span>
  );
}

export const GlobalSearch = forwardRef<HTMLInputElement, GlobalSearchProps>(function GlobalSearch(
  {
    query, onQueryChange, scopeKbId, scopeLabel,
    onOpenTopic, onOpenSource, canOpenSource, onOpenChat, onOpenMessage, onShowAllTopics, defaultGroups, onClose, onAskAgent,
  },
  ref,
) {
  const { t } = useTheme();
  const { state, search, hasSearched } = useGlobalSearch();

  /* ⌘K / Ctrl+K focuses the field from anywhere on the page. The shell header
     and a topic view each mount their own instance, in different views,
     so only one is mounted at a time; a field inside a hidden or inert
     subtree ignores the key all the same. */
  const fieldRef = useRef<HTMLInputElement | null>(null);
  const setFieldRef = useCallback((el: HTMLInputElement | null) => {
    fieldRef.current = el;
    assignRef(ref, el);
  }, [ref]);
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const field = fieldRef.current;
      if (e.defaultPrevented || !isSearchShortcut(e) || !field || field.closest('[hidden], [inert]')) return;
      e.preventDefault();
      field.focus();
      field.select();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
  const [open, setOpen] = useState(false);
  /* Search field or agent composer (Tab switches). The text is the caller's
     `query` in both, so it survives the switch. */
  const [mode, setMode] = useState<'search' | 'ask'>('search');
  const switchedBack = useRef(false);
  /* Leaving for the composer unmounts the field, and its blur reports the list
     closed: that is no dismissal, the palette stays. */
  const switchingToAsk = useRef(false);
  // Back from the composer: the field takes the focus again (and opens its list on it).
  useLayoutEffect(() => {
    if (mode !== 'search' || !switchedBack.current) return;
    switchedBack.current = false;
    fieldRef.current?.focus();
  }, [mode]);
  /* Widened past `scopeKbId` for the current query (KI-838). Mirrored in a
     ref because `ComboboxInput` calls `onValueChange` and then
     `onOpenChange` in ONE event, before a re-render: the open handler must
     see the reset the keystroke just made, not the value it closed over. */
  const [widened, setWidenedState] = useState(false);
  const widenedRef = useRef(false);
  const setWidened = (next: boolean) => {
    widenedRef.current = next;
    setWidenedState(next);
  };
  /* The widen row is a `ComboboxItem`, and the DS closes the list after every
     item's `onSelect`. For that one row the close is refused here — the whole
     point is to show the widened results in the same open list. */
  const keepOpen = useRef(false);
  const scoped = !!scopeKbId && !widened;

  const handleQuery = (next: string) => {
    onQueryChange(next);
    setWidened(false);
    search(next, scopeKbId);
  };

  const handleOpenChange = (next: boolean) => {
    if (!next && keepOpen.current) {
      keepOpen.current = false;
      return;
    }
    if (!next && switchingToAsk.current) return;
    const reopening = next && !open;
    setOpen(next);
    if (!next) {
      onClose?.();
      return;
    }
    // A fresh instance can hold remembered text it never searched for (the
    // chrome was rebuilt after the Discover row). ↓ then opens the list, so
    // ask for results rather than opening onto nothing. Typing never reaches
    // this branch: `ComboboxInput` fires `onValueChange` — and so `search` —
    // before it asks to open.
    if (!hasSearched()) {
      search(query, scopeKbId);
      return;
    }
    // Widening lasts for one query: reopening the list starts scoped again.
    if (reopening && widenedRef.current) {
      setWidened(false);
      search(query, scopeKbId);
    }
  };

  const widen = () => {
    keepOpen.current = true;
    setWidened(true);
    search(query);
  };

  /** Leaves the chrome for a hit: the text has done its job. */
  const leaveWith = (go: () => void) => {
    onQueryChange('');
    setWidened(false);
    search('');
    go();
  };

  const trimmed = query.trim();
  const defaults = (defaultGroups ?? []).filter((g) => g.items.length > 0);
  // Until the text is long enough to search, the defaults stay: the palette never collapses to
  // the bare field while someone types its first letters.
  const showDefaults = Array.from(trimmed).length < SEARCH_MIN_QUERY_CHARS && defaults.length > 0;
  /* The field opens its list on focus and on a click into an already-focused
     field (after Escape closed the list): the defaults while the text is too
     short, the results for the text kept from the last time the palette was
     open — the palette never shows the bare field. */
  const openDefaults = () => {
    // Through `handleOpenChange`: text a fresh field never searched for is searched now.
    if (!open && (showDefaults || isSearchableQuery(query))) handleOpenChange(true);
  };
  const results = !showDefaults && state.status === 'done' ? state.results : null;
  // Scoped mode drops the Topics group: every hit is in the one topic anyway.
  const topics = results && !scoped ? results.topics : [];
  const sources = results ? (canOpenSource ? results.sources.filter(canOpenSource) : results.sources) : [];
  const chats = results?.chats ?? [];
  const messages = results?.messages ?? [];
  const nothingFound = !!results && topics.length + sources.length
    + chats.length + messages.length === 0;
  // The row is offered once a scoped request has settled, found or not —
  // an empty topic and a vanished one are exactly when it helps most.
  const offerWiden = !showDefaults && scoped && (state.status === 'done' || state.status === 'not-found');
  const fieldLabel = scoped && scopeLabel
    ? t('topicSearchPlaceholder').replace('{topic}', scopeLabel)
    : t('globalSearchPlaceholder');

  if (mode === 'ask' && onAskAgent) {
    return (
      <AskAgentComposer
        value={query}
        onValueChange={onQueryChange}
        onSearch={() => {
          switchingToAsk.current = false;
          switchedBack.current = true;
          setMode('search');
          // The text may have changed in the composer: the list shows its results, not the old ones.
          search(query, widenedRef.current ? undefined : scopeKbId);
        }}
        onSend={(prompt) => leaveWith(() => onAskAgent(prompt))}
      />
    );
  }

  return (
    <Combobox
      size="palette"
      shouldFilter={false}
      open={open && (isSearchableQuery(query) || showDefaults)}
      onOpenChange={handleOpenChange}
    >
      <ComboboxInput
        ref={setFieldRef}
        aria-label={fieldLabel}
        aria-keyshortcuts={SEARCH_KEYSHORTCUT}
        placeholder={fieldLabel}
        leadingIcon={<Search aria-hidden="true" />}
        shortcutHint={(
          <KbdGroup>
            <Kbd>{IS_APPLE ? '⌘' : t('kbdCtrl')}</Kbd>
            <Kbd>K</Kbd>
          </KbdGroup>
        )}
        value={query}
        onValueChange={handleQuery}
        onFocus={openDefaults}
        onClick={openDefaults}
        onKeyDown={(event) => {
          // Tab switches to the agent composer instead of moving focus out of the palette.
          if (event.key !== 'Tab' || event.shiftKey || !onAskAgent) return;
          event.preventDefault();
          switchingToAsk.current = true;
          setOpen(false);
          setMode('ask');
        }}
        onDismiss={onClose}
        dismissLabel={t('close')}
      />
      <ComboboxContent>
        {!showDefaults && state.status === 'loading' ? (
          <ComboboxLoading label={t('globalSearchLoading')}>{t('globalSearchLoading')}</ComboboxLoading>
        ) : null}
        {!showDefaults && state.status === 'rate-limited' ? (
          <p role="status" className="m-0 px-3 py-6 text-center text-sm text-on-surface-variant">
            {t('globalSearchRateLimited')}
          </p>
        ) : null}
        {!showDefaults && state.status === 'not-found' ? (
          <p role="status" className="m-0 px-3 py-6 text-center text-sm text-on-surface-variant">
            {t('topicSearchTopicUnavailable')}
          </p>
        ) : null}
        {/* Scoped and empty: the widen row is still an option, so the DS
            `ComboboxEmpty` (which renders only for zero options) cannot say it. */}
        {offerWiden && nothingFound ? (
          <p role="status" className="m-0 px-3 py-6 text-center text-sm text-on-surface-variant">
            {t('topicSearchNoResults').replace('{query}', trimmed)}
          </p>
        ) : null}
        {!showDefaults && state.status === 'error' ? (
          <p role="status" className="m-0 px-3 py-6 text-center text-sm text-on-surface-variant">
            {t('globalSearchError')}
          </p>
        ) : null}
        {results && !offerWiden ? (
          <ComboboxEmpty>{t('globalSearchNoResults').replace('{query}', trimmed)}</ComboboxEmpty>
        ) : null}
        <ComboboxList label={t('globalSearchResults')}>
          {showDefaults ? defaults.map((group) => (
            <ComboboxGroup key={group.heading} heading={group.heading}>
              {group.items.map((item) => (
                <ComboboxItem key={item.id} value={`default:${item.id}`} onSelect={item.onSelect}>
                  {item.icon}
                  <HitText primary={item.label} />
                </ComboboxItem>
              ))}
            </ComboboxGroup>
          )) : null}
          {results ? (
            <>
              {topics.length > 0 ? (
                <ComboboxGroup heading={t('globalSearchGroupTopics')}>
                  {topics.map((hit) => (
                    <ComboboxItem
                      key={hit.id}
                      value={`topic:${hit.id}`}
                      onSelect={() => leaveWith(() => onOpenTopic(hit))}
                    >
                      <BookOpen aria-hidden="true" />
                      <HitText primary={hit.name} secondary={hit.description ?? undefined} />
                    </ComboboxItem>
                  ))}
                  {onShowAllTopics ? (
                    <ComboboxItem
                      value="topic:show-all-in-discover"
                      onSelect={() => onShowAllTopics(trimmed)}
                    >
                      <Compass aria-hidden="true" />
                      <HitText primary={t('globalSearchShowAllInDiscover')} />
                    </ComboboxItem>
                  ) : null}
                </ComboboxGroup>
              ) : null}
              {sources.length > 0 ? (
                <ComboboxGroup heading={t('globalSearchGroupSources')}>
                  {sources.map((hit) => (
                    <ComboboxItem
                      key={hit.id}
                      value={`source:${hit.id}`}
                      onSelect={() => leaveWith(() => onOpenSource(hit))}
                    >
                      <FileText aria-hidden="true" />
                      <HitText primary={hit.name} secondary={hit.kbName} />
                    </ComboboxItem>
                  ))}
                </ComboboxGroup>
              ) : null}
              {chats.length > 0 ? (
                <ComboboxGroup heading={t('globalSearchGroupChats')}>
                  {chats.map((hit) => (
                    <ComboboxItem
                      key={hit.id}
                      value={`chat:${hit.id}`}
                      onSelect={() => leaveWith(() => onOpenChat(hit))}
                    >
                      <MessageSquare aria-hidden="true" />
                      <HitText primary={hit.title} secondary={hit.kbName} />
                    </ComboboxItem>
                  ))}
                </ComboboxGroup>
              ) : null}
              {messages.length > 0 ? (
                <ComboboxGroup heading={t('globalSearchGroupMessages')}>
                  {messages.map((hit) => (
                    <ComboboxItem
                      key={hit.id}
                      value={`message:${hit.id}`}
                      onSelect={() => leaveWith(() => onOpenMessage(hit))}
                    >
                      <TextQuote aria-hidden="true" />
                      <HitText primary={hit.chatTitle} secondary={<Snippet text={hit.snippet} />} />
                    </ComboboxItem>
                  ))}
                </ComboboxGroup>
              ) : null}
            </>
          ) : null}
          {offerWiden ? (
            <>
              {!nothingFound ? <ComboboxSeparator alwaysRender /> : null}
              <ComboboxItem value="scope:all-topics" onSelect={widen}>
                <Globe aria-hidden="true" />
                <HitText primary={t('topicSearchAllTopics')} />
              </ComboboxItem>
            </>
          ) : null}
        </ComboboxList>
        <ComboboxFooter
          hints={[
            { keys: ['↵'], label: t('searchFooterOpen') },
            { keys: ['↑', '↓'], label: t('searchFooterNavigate') },
            ...(onAskAgent ? [{ keys: ['Tab'], label: t('agentPrompt') }] : []),
            { keys: ['esc'], label: t('searchFooterClose') },
          ]}
        >
          {scoped && scopeLabel ? scopeLabel : t('searchFooterAllTopics')}
        </ComboboxFooter>
      </ComboboxContent>
    </Combobox>
  );
});
