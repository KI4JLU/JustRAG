import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { LockIcon } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import {
  Badge,
  cn,
  fieldVariants,
  Skeleton as SkeletonBar,
  SplitBoardBody,
  SplitBoardCorner,
  splitBoardInsetClassName,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  type FloatingToolbarAnchor,
} from '@ki4jlu/design-system';
import { changePieces, diffWords } from './diff';
import { FormattedDocument } from './FormattedDocument';
import { FormattedText } from './FormattedText';
import { rendersHere } from './formatView';
import { BOARD_CLASSES, boardHtml, boardTextSize, caretOffset, changesHtml, restoreCaret } from './boardHtml';
import { SentenceMenu, type MenuAnchor } from './SentenceMenu';
import { SKELETON_EM_PER_LETTER, skeletonWords } from './skeleton';
import type { TranslatorStore } from './translatorStore';
import { TYPING_PAUSE_MS } from './translatorStore';

interface OutputBoardProps {
  id: string;
  store: TranslatorStore;
  /** Accessible name of the result. */
  label: string;
  /** The language of the result, for pronunciation. */
  language: string | undefined;
  /** Text size, in step with the source. */
  small: boolean;
  /** A sentence of the result is pointed at or opened: its source sentence, or `null`. */
  onSourceHover: (index: number | null) => void;
  /** `top`: where the opened sentence starts on screen, so the source can line up with it. */
  onSourceActive: (index: number | null, top?: number) => void;
}

/**
 * The result: an editable board of sentences. A click on a sentence opens its menu (undo,
 * other wordings, other words, into the source); typing edits the result, which is laid out
 * again once typing pauses. Rewriting with "show changes" shows the changes instead, locked.
 * With formatting on, the result is shown as formatted markdown instead, read-only, with the
 * changes marked in it when they are shown: the editable board stays mounted behind it, so
 * switching back keeps the text, the menu and the caret's place.
 */
export function OutputBoard({ id, store, label, language, small, onSourceHover, onSourceActive }: OutputBoardProps) {
  const { t } = useTheme();
  const state = store.getState();
  const mode = store.textMode;
  const buffer = store.buffer;
  const ref = useRef<HTMLDivElement>(null);
  // The formatted result (HTML, LaTeX, code), whose sentences open the same menu.
  const documentRef = useRef<HTMLDivElement>(null);
  const typing = useRef(false);
  const relayout = useRef<ReturnType<typeof setTimeout> | null>(null);
  // The clicked sentence, and what the toolbar hangs on: the sentence is looked up when measured
  // (the board is redrawn from the state, so the element of the click may be gone by then).
  const [menu, setMenu] = useState<{
    anchor: MenuAnchor;
    place: FloatingToolbarAnchor;
    /** Opened from the keyboard: focus moves into the menu, so its arrow keys work at once. */
    keyboard: boolean;
  } | null>(null);
  const anchor = menu?.anchor ?? null;

  const target = buffer.targetSentences.join('');
  const showChanges = mode === 'rephrase' && state.showChanges && !!buffer.lastSourceText && !!target.trim();
  // The surface follows the switch, also while the result is empty: the result is read-only when
  // formatted. Markup and code with the changes shown are shown plain: the markdown renderer that
  // marks changes would drop an HTML page, and the document has no place for them.
  const formatted = store.showsFormatted && !(showChanges && rendersHere(store.sourceFormat));
  // The plain board shows the changes locked; formatted, the formatted result shows them itself.
  const locked = showChanges && !formatted;
  const changes = useMemo(
    () => (showChanges && formatted ? changePieces(diffWords(buffer.lastSourceText, target)) : undefined),
    [showChanges, formatted, buffer.lastSourceText, target],
  );
  const deletedLabel = t('translatorDiffDeleted');
  const insertedLabel = t('translatorDiffInserted');
  const pending = state.pendingSentences;
  // The board's HTML: built when the board is painted, not on every render, and not at all while
  // someone types in it (the keystroke would wait for the sentences to be mapped and diffed again;
  // the board is laid out once typing pauses).
  const buildHtml = (): string =>
    locked
      ? changesHtml(buffer.lastSourceText, target, { deleted: deletedLabel, inserted: insertedLabel })
      : boardHtml({
          sentences: buffer.targetSentences,
          mapping: buffer.baselineTargetSentences.length > 0 ? store.mapping() : null,
          highlightAgainst:
            mode === 'rephrase' && !state.showChanges && buffer.lastSourceText ? buffer.lastSourceText : null,
          loading: pending ?? [],
        });
  const build = useRef(buildHtml);
  useLayoutEffect(() => {
    build.current = buildHtml;
  });
  // The state moved on under the fingers of someone typing: the board is behind it.
  const stale = useRef(false);
  const caretAtOpen = useRef<number | null>(null);
  const caretToRestore = useRef<number | null>(null);

  // Rebuilt from the state, but not under the fingers of someone typing in it.
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    if (typing.current) {
      stale.current = true;
      return;
    }
    stale.current = false;
    const html = build.current();
    if (element.innerHTML !== html) element.innerHTML = html;
    if (anchor) {
      element
        .querySelectorAll(`.sentence-item[data-index="${anchor.index}"]`)
        .forEach((sentence) => sentence.setAttribute('data-active', 'true'));
      if (anchor.tokenIndex !== null) {
        element
          .querySelector<HTMLElement>(`.sentence-item[data-index="${anchor.index}"] .word-item[data-token-index="${anchor.tokenIndex}"]`)
          ?.setAttribute('data-active', 'true');
      }
    }
    if (caretToRestore.current !== null && document.activeElement === element) {
      restoreCaret(element, caretToRestore.current);
    }
    caretToRestore.current = null;
    // The mapping follows the sentences (and what they are mapped from), which the store replaces
    // on every change; the buffer itself is replaced with every keystroke in the source, which
    // must not redo the mapping and the changes of a long result.
  }, [
    locked,
    target,
    buffer.targetSentences,
    buffer.baselineTargetSentences,
    buffer.sourceSentences,
    buffer.lastSourceText,
    mode,
    state.showChanges,
    pending,
    deletedLabel,
    insertedLabel,
    anchor,
  ]);

  useEffect(
    () => () => {
      if (relayout.current) clearTimeout(relayout.current);
    },
    [],
  );

  const layOut = (): void => {
    const element = ref.current;
    if (relayout.current) clearTimeout(relayout.current);
    relayout.current = null;
    const behind = typing.current || stale.current;
    typing.current = false;
    // Nothing was typed since the board was painted: it is as the state has it.
    if (!element || !behind) return;
    stale.current = false;
    const focused = document.activeElement === element;
    const caret = focused ? caretOffset(element) : null;
    const html = build.current();
    if (element.innerHTML !== html) element.innerHTML = html;
    if (caret !== null) restoreCaret(element, caret);
  };

  const closeMenu = (): void => {
    const fromKeyboard = menu?.keyboard === true;
    setMenu(null);
    onSourceActive(null);
    // The toolbar has no trigger to give focus back to: the caret goes back to where it was.
    const board = ref.current;
    if (fromKeyboard && board && !board.contains(document.activeElement)) {
      board.focus();
      // Closing the menu redraws the board (its sentence is no longer marked), which drops the
      // selection: the effect below puts the caret back once it has.
      caretToRestore.current = caretAtOpen.current;
    }
  };

  // Switching formatting draws the result anew: an open sentence menu closes, on both sides.
  const [wasFormatted, setWasFormatted] = useState(formatted);
  if (wasFormatted !== formatted) {
    setWasFormatted(formatted);
    setMenu(null);
  }
  useEffect(() => {
    onSourceActive(null);
  }, [formatted, onSourceActive]);

  const openFor = (sentence: HTMLElement, word: HTMLElement | null, keyboard: boolean, board: HTMLElement | null = ref.current): void => {
    if (!board) return;
    const index = Number(sentence.dataset.index);
    const source = sentence.dataset.sourceIndex;
    setMenu({
      anchor: {
        index,
        tokenIndex: word?.dataset.tokenIndex !== undefined ? Number(word.dataset.tokenIndex) : null,
        word: word?.textContent ?? null,
        hasSource: source !== undefined,
      },
      place: {
        getBoundingClientRect: () =>
          board.querySelector(`.sentence-item[data-index="${index}"]`)?.getBoundingClientRect() ?? new DOMRect(),
      },
      keyboard,
    });
    onSourceActive(source !== undefined ? Number(source) : null, sentence.getBoundingClientRect().top);
  };

  const open = (event: React.MouseEvent<HTMLDivElement>): void => {
    if (locked || state.loading) return;
    const targetElement = event.target as HTMLElement;
    const sentence = targetElement.closest<HTMLElement>('.sentence-item');
    if (sentence) openFor(sentence, targetElement.closest<HTMLElement>('.word-item'), false);
  };

  // The menu from the keyboard: on the sentence (and word) the caret is in. The context-menu key
  // and Shift+F10 are the platform's keys for it; Alt+Enter is the one a laptop has.
  const openFromCaret = (event: React.KeyboardEvent<HTMLDivElement>): void => {
    const asked =
      event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey) || (event.key === 'Enter' && event.altKey);
    if (!asked || locked || state.loading) return;
    event.preventDefault();
    const node = window.getSelection()?.anchorNode ?? null;
    const element = node instanceof HTMLElement ? node : (node?.parentElement ?? null);
    if (!element || !ref.current?.contains(element)) return;
    const sentence = element.closest<HTMLElement>('.sentence-item');
    if (!sentence) return;
    caretAtOpen.current = caretOffset(ref.current);
    openFor(sentence, element.closest<HTMLElement>('.word-item'), true);
  };

  const hover = (event: React.MouseEvent<HTMLDivElement>): void => {
    const sentence = (event.target as HTMLElement).closest<HTMLElement>('.sentence-item');
    const source = sentence?.dataset.sourceIndex;
    onSourceHover(source !== undefined ? Number(source) : null);
  };

  const fullSkeleton = state.loading && state.pendingSentences === null;
  const showFormatted = formatted && !fullSkeleton;
  // The formatted result of a page, a LaTeX document or code: its sentences open the menu as on the board.
  const showDocument = showFormatted && rendersHere(store.sourceFormat);
  const mapping = useMemo(
    () => (showDocument && buffer.baselineTargetSentences.length > 0 ? store.mapping() : null),
    // The mapping follows the sentences, which the store replaces on every change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [showDocument, buffer.targetSentences, buffer.baselineTargetSentences, buffer.sourceSentences, mode],
  );

  const openInDocument = (event: React.MouseEvent<HTMLElement>): void => {
    if (state.loading) return;
    const element = event.target as HTMLElement;
    const sentence = element.closest<HTMLElement>('.sentence-item');
    if (sentence) openFor(sentence, element.closest<HTMLElement>('.word-item'), false, documentRef.current);
  };

  return (
    <SplitBoardBody>
      {locked ? (
        <SplitBoardCorner inset="badge">
          <Tooltip>
            <TooltipTrigger asChild>
              <Badge appearance="text" tone="neutral" tabIndex={0} aria-label={t('translatorLocked')}>
                <LockIcon aria-hidden="true" className="size-4" />
              </Badge>
            </TooltipTrigger>
            <TooltipContent>{t('translatorLocked')}</TooltipContent>
          </Tooltip>
        </SplitBoardCorner>
      ) : null}
      {fullSkeleton ? (
        <Skeleton
          source={buffer.source}
          small={small}
          label={t(mode === 'rephrase' ? 'translatorRephrasing' : 'translatorTranslating')}
        />
      ) : null}
      {showDocument ? (
        // The result is in the source's format: an HTML page comes back as one, and so on.
        <FormattedDocument
          ref={documentRef}
          raw={target}
          format={store.sourceFormat}
          small={small}
          language={language}
          sentences={buffer.targetSentences}
          sentenceClassName={BOARD_CLASSES.sentence}
          mapping={mapping}
          active={anchor?.index ?? null}
          activeToken={anchor?.tokenIndex ?? null}
          aria-label={label}
          aria-busy={state.loading}
          onClick={openInDocument}
          onMouseOver={hover}
          onMouseLeave={() => onSourceHover(null)}
        />
      ) : showFormatted ? (
        <FormattedText
          text={target}
          changes={changes}
          small={small} language={language} aria-label={label} aria-busy={state.loading} />
      ) : null}
      <span id={`${id}-menu-hint`} className="sr-only">
        {t('translatorSentenceMenuHint')}
      </span>
      <div
        ref={ref}
        id={id}
        role="textbox"
        aria-multiline="true"
        aria-label={label}
        aria-busy={state.loading}
        lang={language}
        dir="auto"
        contentEditable={!locked && !state.loading}
        suppressContentEditableWarning
        spellCheck={false}
        tabIndex={0}
        aria-keyshortcuts="Alt+Enter Shift+F10"
        aria-describedby={`${id}-menu-hint`}
        onClick={open}
        onKeyDown={openFromCaret}
        onMouseOver={hover}
        // The pointer's highlight of a source sentence gives way to the keyboard.
        onFocus={() => onSourceHover(null)}
        onMouseLeave={() => onSourceHover(null)}
        onInput={() => {
          const element = ref.current;
          if (!element) return;
          typing.current = true;
          store.setTarget(element.innerText);
          closeMenu();
          if (relayout.current) clearTimeout(relayout.current);
          relayout.current = setTimeout(layOut, TYPING_PAUSE_MS);
        }}
        onBlur={() => setTimeout(layOut, 50)}
        onKeyUp={(event) => {
          if (event.key.startsWith('Arrow') && typing.current) setTimeout(layOut, 10);
        }}
        onMouseUp={() => {
          if (typing.current) setTimeout(layOut, 10);
        }}
        onPaste={(event) => {
          // Pasted rich text (tables, pictures) would not survive; its words do.
          event.preventDefault();
          document.execCommand('insertText', false, event.clipboardData.getData('text/plain'));
        }}
        // An editable field like the source beside it: the DS's inline field, with the insets
        // the two share. While sentences are redone it cannot be typed in, and shows the
        // fields' disabled look (a div takes no `:disabled`).
        className={cn(
          fieldVariants({ variant: 'inline' }),
          'min-h-72 flex-1 overflow-y-auto whitespace-pre-wrap break-words',
          splitBoardInsetClassName,
          boardTextSize(small),
          (fullSkeleton || showFormatted) && 'hidden',
          state.pendingSentences && 'opacity-60',
        )}
      />
      {menu && (!showFormatted || showDocument) ? (
        <SentenceMenu
          // A click on another sentence or word opens its menu afresh, suggestions closed.
          key={`${menu.anchor.index}-${menu.anchor.tokenIndex}`}
          store={store}
          anchor={menu.anchor}
          place={menu.place}
          keyboard={menu.keyboard}
          onClose={closeMenu}
        />
      ) : null}
    </SplitBoardBody>
  );
}

/**
 * Bars standing in for the result while it is made: one per word of the source, as wide as the
 * word, set inline in the board's own type size and insets. They wrap, vary in length and break
 * into paragraphs where the text will, so the placeholder has the shape of what was typed.
 */
function Skeleton({ source, label, small }: { source: string; label: string; small: boolean }) {
  return (
    <div
      role="status"
      aria-label={label}
      className={cn('min-h-72 flex-1 overflow-hidden break-words', splitBoardInsetClassName, boardTextSize(small))}
    >
      {skeletonWords(source).map((words, index) => {
        // An empty line keeps its height with an invisible character, as in the text.
        if (words.length === 0) {
          return (
            <div key={index} aria-hidden="true" className="invisible">
              &nbsp;
            </div>
          );
        }
        return (
          <div key={index} aria-hidden="true">
            {words.map((word, wordIndex) => (
              <span
                key={wordIndex}
                className="me-[0.35em] inline-block align-middle"
                style={{ width: `${Math.max(0.8, [...word].length * SKELETON_EM_PER_LETTER)}em` }}
              >
                <SkeletonBar className="h-[0.7em] w-full" />
              </span>
            ))}
          </div>
        );
      })}
    </div>
  );
}
