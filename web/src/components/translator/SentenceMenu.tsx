import { useEffect, useRef, useState } from 'react';
import { ArrowLeftToLineIcon, Undo2Icon, WandSparklesIcon, XIcon } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import {
  Badge,
  Button,
  cn,
  FloatingToolbar,
  FloatingToolbarSeparator,
  IconAction,
  MenuItem,
  Popover,
  PopoverAnchor,
  PopoverContent,
  Separator,
  Spinner,
  type FloatingToolbarAnchor,
} from '@ki4jlu/design-system';
import { BOARD_CLASSES } from './boardHtml';
import { diffWords } from './diff';
import { sentenceTokens } from './sentences';
import type { SuggestionTarget, TranslatorStore } from './translatorStore';

/** The sentence (and word) of the result that was clicked. */
export interface MenuAnchor {
  index: number;
  /** The clicked word, if the click hit one. */
  tokenIndex: number | null;
  word: string | null;
  /** Whether the sentence came from the source; the user's own ones can go into it. */
  hasSource: boolean;
}

interface SentenceMenuProps {
  store: TranslatorStore;
  anchor: MenuAnchor;
  /** The sentence the toolbar hangs on: measured when asked, so it follows the redrawn board. */
  place: FloatingToolbarAnchor;
  /** Opened from the keyboard: focus goes into the toolbar and, from there, into the suggestions. */
  keyboard?: boolean;
  onClose: () => void;
}

/**
 * The menu over a clicked sentence of the result: undo the user's change of it, move a sentence
 * of their own into the source, ask for other wordings of the sentence or other words for the
 * clicked word. It is the design system's `FloatingToolbar`; suggestions open in a `Popover` under
 * it, and picking one puts it in.
 */
export function SentenceMenu({ store, anchor, place, keyboard = false, onClose }: SentenceMenuProps) {
  const { t } = useTheme();
  const toolbar = useRef<HTMLDivElement>(null);
  const [kind, setKind] = useState<SuggestionTarget['kind'] | null>(null);
  const [suggestions, setSuggestions] = useState<string[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const request = useRef<AbortController | null>(null);
  // Whether there is a change to undo, as the menu opened: undoing does not look again.
  const [changed] = useState(() => store.isSentenceChanged(anchor.index));

  useEffect(() => () => request.current?.abort(), []);

  const target = (which: SuggestionTarget['kind']): SuggestionTarget => ({
    index: anchor.index,
    tokenIndex: anchor.tokenIndex,
    kind: which,
  });

  const load = async (which: SuggestionTarget['kind'], more = false): Promise<void> => {
    setKind(which);
    setFailed(false);
    const cached = more ? undefined : store.cachedSuggestions(target(which));
    if (cached) {
      // A request still out for the other kind must not overwrite this list when it returns.
      request.current?.abort();
      request.current = null;
      setLoading(false);
      setSuggestions(cached);
      return;
    }
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    if (!more) setSuggestions(null);
    try {
      const next = await store.loadSuggestions(target(which), more, controller.signal);
      if (!controller.signal.aborted) setSuggestions(next);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      if (request.current === controller) setLoading(false);
    }
  };

  const apply = (text: string): void => {
    if (!kind) return;
    const which = target(kind);
    onClose();
    void store.applySuggestion(which, text);
  };

  const moveInList = (event: React.KeyboardEvent<HTMLDivElement>): void => {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp' && event.key !== 'Home' && event.key !== 'End') return;
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled)'));
    if (items.length === 0) return;
    const at = items.indexOf(document.activeElement as HTMLElement);
    const last = items.length - 1;
    const next =
      event.key === 'Home' ? 0 : event.key === 'End' ? last : event.key === 'ArrowDown' ? (at < last ? at + 1 : 0) : at > 0 ? at - 1 : last;
    event.preventDefault();
    items[next]?.focus();
  };

  const original = kind ? store.suggestionOriginal(target(kind)) : '';
  const options = suggestions?.filter((suggestion) => suggestion && suggestion !== original) ?? [];

  return (
    <FloatingToolbar
      ref={toolbar}
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      anchor={place}
      // Focus moves in only when the keyboard asked for the menu (Alt+Enter); a click leaves it.
      // eslint-disable-next-line jsx-a11y/no-autofocus
      autoFocus={keyboard}
      label={t('translatorSentenceMenu')}
    >
      {anchor.hasSource ? (
        <IconAction
          label={t('translatorSentenceUndo')}
          disabled={!changed}
          // The menu stays open over the sentence put back.
          onClick={() => store.undoSentence(anchor.index)}
        >
          <Undo2Icon aria-hidden="true" className="size-4" />
        </IconAction>
      ) : (
        <IconAction
          label={t('translatorSentencePushToSource')}
          onClick={() => {
            onClose();
            void store.pushToSource(anchor.index);
          }}
        >
          <ArrowLeftToLineIcon aria-hidden="true" className="size-4" />
        </IconAction>
      )}
      <FloatingToolbarSeparator />
      {/* A ghost Button shows itself pressed by its `aria-pressed`. */}
      <Button
        type="button"
        variant="ghost"
        size="sm"
        aria-pressed={kind === 'sentence'}
        onClick={() => void load('sentence')}
      >
        {t('translatorSentenceRephrase')}
      </Button>
      <FloatingToolbarSeparator />
      <Button
        type="button"
        variant="ghost"
        size="sm"
        aria-pressed={kind === 'word'}
        disabled={anchor.tokenIndex === null}
        onClick={() => void load('word')}
      >
        {t('translatorSentenceReplaceWord')}
      </Button>
      <FloatingToolbarSeparator />
      <IconAction label={t('translatorSentenceClose')} onClick={onClose}>
        <XIcon aria-hidden="true" className="size-4" />
      </IconAction>
      {/* The suggestions hang under the toolbar; a popover inside the toolbar's tree keeps a
          click in them from counting as "outside" for it. */}
      <Popover open={kind !== null} onOpenChange={(open) => !open && setKind(null)}>
        <PopoverAnchor virtualRef={toolbar} />
        {kind ? (
          <PopoverContent
            role="listbox"
            aria-label={t(kind === 'word' ? 'translatorSentenceWords' : 'translatorSentenceAlternatives')}
            aria-busy={loading}
            align="start"
            // By pointer, focus stays where it was, in the board. From the keyboard it moves into
            // the list (↑ ↓ move, Enter picks) and Escape gives it back to the toolbar.
            onOpenAutoFocus={(event) => {
              if (!keyboard) event.preventDefault();
            }}
            onCloseAutoFocus={(event) => {
              if (!keyboard) event.preventDefault();
            }}
            onKeyDown={moveInList}
            className="flex w-auto max-w-lg flex-col overflow-hidden p-0 py-1"
          >
            <Proposal text={original} kind={kind} store={store} anchor={anchor} original onPick={() => apply(original)} />
            <Separator />
            {options.map((option) => (
              <Proposal
                key={option}
                text={option}
                compareTo={original}
                kind={kind}
                store={store}
                anchor={anchor}
                onPick={() => apply(option)}
              />
            ))}
            {/* The status rows sit on the MenuItems' insets. */}
            {loading ? (
              <div className="px-3 py-2">
                <Badge appearance="text" tone="neutral">
                  <Spinner size="sm" />
                  <span className={BOARD_CLASSES.loading}>{original || '...'}</span>
                </Badge>
              </div>
            ) : failed ? (
              <div role="alert" className="px-3 py-2">
                <Badge appearance="text" tone="error">
                  {t('translatorSentenceFailed')}
                </Badge>
              </div>
            ) : (
              <MenuItem type="button" onClick={() => void load(kind, true)}>
                <WandSparklesIcon aria-hidden="true" className="size-4" />
                <span>{t('translatorSentenceMore')}</span>
              </MenuItem>
            )}
          </PopoverContent>
        ) : null}
      </Popover>
    </FloatingToolbar>
  );
}

/**
 * One suggestion: a sentence with its new words highlighted, or the word in its context with the
 * new word in bold. The first one is the text as it is.
 */
function Proposal({
  text,
  compareTo,
  kind,
  store,
  anchor,
  original,
  onPick,
}: {
  text: string;
  compareTo?: string;
  kind: SuggestionTarget['kind'];
  store: TranslatorStore;
  anchor: MenuAnchor;
  original?: boolean;
  onPick: () => void;
}) {
  let content: React.ReactNode;
  // Cut contexts are marked with three dots.
  if (kind === 'word' && anchor.tokenIndex !== null) {
    const tokens = sentenceTokens(store.buffer.targetSentences[anchor.index] ?? '');
    const from = Math.max(0, anchor.tokenIndex - 2);
    const to = Math.min(tokens.length, anchor.tokenIndex + 3);
    content = (
      <>
        {'„'}
        {from > 0 ? '...' : null}
        {tokens
          .slice(from, to)
          .map((token, index) => (from + index === anchor.tokenIndex ? <b key={index}>{text}</b> : token))}
        {to < tokens.length ? '...' : null}
        {'“'}
      </>
    );
  } else if (compareTo !== undefined && compareTo !== text) {
    content = diffWords(compareTo, text)
      .filter((part) => part.type !== 'delete')
      .map((part, index) =>
        part.type === 'insert' ? (
          <span key={index} className={BOARD_CLASSES.inserted}>
            {part.text}
          </span>
        ) : (
          part.text
        ),
      );
  } else {
    content = `„${text.trim()}“`;
  }
  return (
    <MenuItem type="button" role="option" aria-selected={false} onClick={onPick}>
      {/* The text as it is, muted. */}
      <span className={cn('block', original && 'text-on-surface-variant')}>{content}</span>
    </MenuItem>
  );
}
