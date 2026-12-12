import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type SyntheticEvent } from 'react';
import { ArrowLeftRightIcon, LanguagesIcon, WandSparklesIcon, XIcon } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import {
  Badge, Button, Card, cn, CopyButton, IconAction, Label, MarkdownField, SplitBoard, SplitBoardBody, SplitBoardCorner,
  SplitBoardFooter, SplitBoardPane, splitBoardContentClassName, splitBoardInsetClassName, Stack, Textarea,
} from '@ki4jlu/design-system';
import { useToast } from '../../contexts/ToastContext';
import { boardTextSize, sourceBoardHtml } from './boardHtml';
import { LanguageMenu } from './LanguageMenu';
import { looksLikeCode, unescapeMarkdown } from './languageSample';
import { isTranslateShortcut, resolvePreferredTarget, textErrorMessage } from './languages';
import { OutputBoard } from './OutputBoard';
import { splitIntoSentences } from './sentences';
import type { TranslatorStore } from './translatorStore';
import { usePreferredTarget } from './usePreferredTarget';

interface TextBoardProps {
  id: string;
  store: TranslatorStore;
}

/** A count in the browser's number format. */
const count = (length: number): string => length.toLocaleString();

/**
 * Translating and rewriting: the languages on top, the source
 * and the editable result side by side with their counts and actions below, and the main button
 * across the foot of the card. The button only works when something changed since the result;
 * live editing needs none and hides it. The rules between the card's parts are borders in the
 * divider token (`outline-variant`).
 */
export function TextBoard({ id, store }: TextBoardProps) {
  const { t, language } = useTheme();
  const preference = usePreferredTarget(language);
  const toast = useToast();
  const copyLabels = { copy: t('translatorCopy'), copied: t('translatorCopied') };
  const state = store.getState();
  const mode = store.textMode;
  const buffer = store.buffer;
  const translating = mode === 'translate';
  const textRef = useRef<HTMLTextAreaElement>(null);
  const sourceBoardRef = useRef<HTMLDivElement>(null);
  const replacedAll = useRef(false);
  const [focused, setFocused] = useState(false);
  // Formatting on: the source is a markdown field, written and read formatted. It keeps its own
  // document after it was mounted, so a change of the text that did not come from it (clear, swap,
  // a result taken into the source) is loaded by mounting it afresh. Code and markup are never
  // read as markdown: they use the plain field whatever the switch says (`showsFormatted`).
  const formatted = store.showsFormatted;
  // The plain field takes over from the formatted one when code arrives in it: the focus follows.
  const [focusPlain, setFocusPlain] = useState(false);
  useEffect(() => {
    const element = textRef.current;
    if (!focusPlain || !element) return;
    element.focus();
    element.setSelectionRange(element.value.length, element.value.length);
    setFocusPlain(false);
  }, [focusPlain, formatted]);
  // Code pasted into the formatted field goes in as it is, not parsed as markdown (which turns an
  // HTML page into headings and lists, and the result into markdown).
  const pasteCode = (event: ClipboardEvent<HTMLElement>): void => {
    markReplacingAll(event);
    const pasted = event.clipboardData.getData('text/plain');
    if (!looksLikeCode(pasted)) return;
    event.preventDefault();
    event.stopPropagation();
    const whole = replacedAll.current || !buffer.source.trim();
    replacedAll.current = false;
    store.setSource(whole ? pasted : `${buffer.source.trimEnd()}\n${pasted}`, whole);
    setFocusPlain(true);
  };
  const [emitted, setEmitted] = useState(buffer.source);
  const [editorKey, setEditorKey] = useState(0);
  const [focusNext, setFocusNext] = useState(false);
  if (formatted && buffer.source !== emitted) {
    setEmitted(buffer.source);
    setEditorKey((key) => key + 1);
  }
  const [hoveringSource, setHoveringSource] = useState(false);
  const [hoveredSource, setHoveredSource] = useState<number | null>(null);
  const [activeSource, setActiveSource] = useState<number | null>(null);
  // Where on screen the opened result sentence starts: its source sentence lines up with it.
  const [activeTop, setActiveTop] = useState<number | null>(null);
  const openSource = useCallback((index: number | null, top?: number): void => {
    setActiveSource(index);
    setActiveTop(top ?? null);
  }, []);
  // The result the source board was put away for, by pointing at or into the source.
  const [dismissed, setDismissed] = useState<object | null>(null);

  const target = store.targetText;
  const textMax = store.limits.textMax;
  const small = buffer.source.length > 50 || target.length > 50;
  const canRun = store.hasChanges;
  const run = (): void => {
    if (canRun) void store.run();
  };
  const onKeyDown = (event: { key: string; ctrlKey: boolean; metaKey: boolean; preventDefault: () => void }): boolean => {
    if (!isTranslateShortcut(event)) return false;
    event.preventDefault();
    run();
    return true;
  };

  // A result lays the source out as the sentences it was made from, until the
  // pointer or the focus goes into the source; the sentence a result sentence belongs to is
  // marked there while that one is pointed at. So a swap whose request failed still shows the
  // text the result was made from.
  const processed = state.processed[mode];
  const unchanged = buffer.source.trim() === (processed?.text ?? '');
  const marked = activeSource ?? hoveredSource;
  const showSourceBoard =
    !formatted &&
    !focused &&
    !hoveringSource &&
    !!target &&
    ((marked !== null && unchanged) || (processed !== null && dismissed !== processed));

  // The source board lies over the field and scrolls with it: the field takes the wheel and the
  // keys, the board shows the same lines.
  useLayoutEffect(() => {
    const field = textRef.current;
    const board = sourceBoardRef.current;
    if (!field || !board) return;
    const follow = (): void => {
      board.scrollTop = field.scrollTop;
    };
    follow();
    field.addEventListener('scroll', follow);
    return () => field.removeEventListener('scroll', follow);
  }, [showSourceBoard]);

  // A click on a passage of the result scrolls the source so that its passage starts on the
  // same line; without a position (or when the field cannot scroll that far) it comes into view.
  useEffect(() => {
    if (activeSource === null || !showSourceBoard) return;
    const field = textRef.current;
    const passage = sourceBoardRef.current?.querySelector<HTMLElement>(`[data-index="${activeSource}"]`);
    if (!field || !passage) return;
    const top = passage.offsetTop;
    const height = passage.offsetHeight;
    let target: number;
    if (activeTop !== null) {
      target = top - (activeTop - field.getBoundingClientRect().top);
    } else if (top >= field.scrollTop && top + height <= field.scrollTop + field.clientHeight) {
      return;
    } else {
      target = top;
    }
    const max = field.scrollHeight - field.clientHeight;
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
    field.scrollTo({ top: Math.min(max, Math.max(0, target)), behavior: reduced ? 'auto' : 'smooth' });
  }, [activeSource, activeTop, showSourceBoard]);

  // An emptied field starts over on any input event of an emptied field, also one a script sends without a
  // change of the value, which React does not report.
  useEffect(() => {
    const element = textRef.current;
    if (!element) return;
    const onInput = (): void => {
      if (!element.value.trim()) store.setSource(element.value);
    };
    element.addEventListener('input', onInput);
    return () => element.removeEventListener('input', onInput);
  }, [store, formatted]);
  // An input over the whole formatted text replaces it: the plain field's `onBeforeInput` does the same for its text.
  const markReplacingAll = (event: SyntheticEvent<HTMLElement>): void => {
    const root = event.currentTarget.querySelector<HTMLElement>('[role="textbox"]');
    const selection = window.getSelection();
    const squeeze = (value: string): string => value.replace(/\s/g, '');
    const text = squeeze(root?.textContent ?? '');
    replacedAll.current =
      !!root && !!selection && !selection.isCollapsed && root.contains(selection.anchorNode) && !!text && squeeze(selection.toString()).length >= text.length;
  };
  const error = state.error ? textErrorMessage(state.error, mode, t) : null;

  return (
    <Card className="overflow-hidden">
      {/* The swap button in the middle: both languages take an equal share beside it. */}
      <Stack
        direction="row"
        gap="sm"
        align="center"
        justify="center"
        className="min-h-14 border-b border-outline-variant p-stack-sm"
      >
        <div className={cn('flex min-w-0', translating && 'flex-1 justify-end')}>
          <LanguageMenu
            label={t('translatorSource')}
            allowAuto
            value={buffer.sourceLang}
            onChange={(language) => store.setSourceLang(language)}
          />
        </div>
        {translating ? (
          <>
            <IconAction label={t('translatorSwap')} disabled={state.loading} onClick={() => store.swap()}>
              <ArrowLeftRightIcon aria-hidden="true" className="size-4" />
            </IconAction>
            <div className="flex min-w-0 flex-1 justify-start">
              <LanguageMenu
                label={t('translatorTarget')}
                value={buffer.targetLang}
                onChange={(language) => store.setTargetLang(language)}
                preference={{
                  choice: preference.choice,
                  preferred: preference.preferred,
                  onChange: (choice) => {
                    preference.setChoice(choice);
                    store.preferTarget({ preferred: resolvePreferredTarget(choice, language), ui: language });
                  },
                }}
              />
            </div>
          </>
        ) : null}
      </Stack>
      <SplitBoard>
        <SplitBoardPane>
          <SplitBoardBody
            onMouseEnter={() => {
              setHoveringSource(true);
              setDismissed(processed);
            }}
            onMouseLeave={() => setHoveringSource(false)}
          >
            <Label htmlFor={`${id}-text`} className="sr-only">
              {t(translating ? 'translatorText' : 'translatorRephraseText')}
            </Label>
            {formatted ? (
              <MarkdownField
                key={`${mode}-${editorKey}`}
                aria-label={t(translating ? 'translatorText' : 'translatorRephraseText')}
                aria-describedby={`${id}-count`}
                value={buffer.source}
                placeholder={t('translatorPlaceholder')}
                // The field is mounted afresh by "Clear": focus goes back into it, as it does for the plain field.
                // eslint-disable-next-line jsx-a11y/no-autofocus
                autoFocus={focusNext}
                lang={buffer.sourceLang === 'auto' ? undefined : buffer.sourceLang}
                dir="auto"
                size={small ? 'default' : 'lg'}
                className={splitBoardContentClassName}
                onBeforeInputCapture={markReplacingAll}
                onPasteCapture={pasteCode}
                onChange={(markdown) => {
                  // Code typed into the formatted field arrives escaped as markdown: it goes on as typed.
                  const typed = unescapeMarkdown(markdown);
                  const code = looksLikeCode(typed);
                  const value = code ? typed : markdown;
                  setEmitted(value);
                  store.setSource(value, replacedAll.current);
                  replacedAll.current = false;
                  if (code) setFocusPlain(true);
                }}
                onKeyDown={(event) => onKeyDown(event)}
                onFocus={() => {
                  setFocused(true);
                  setFocusNext(false);
                  setDismissed(processed);
                }}
                onBlur={() => setFocused(false)}
              />
            ) : (
            <Textarea
              ref={textRef}
              id={`${id}-text`}
              variant="inline"
              value={buffer.source}
              maxLength={textMax}
              dir="auto"
              lang={buffer.sourceLang === 'auto' ? undefined : buffer.sourceLang}
              aria-describedby={`${id}-count ${id}-hint`}
              aria-keyshortcuts="Control+Enter Meta+Enter"
              onBeforeInput={() => {
                const element = textRef.current;
                replacedAll.current =
                  !!element &&
                  element.value.length > 0 &&
                  element.selectionStart === 0 &&
                  element.selectionEnd === element.value.length;
              }}
              onChange={(event) => {
                store.setSource(event.target.value, replacedAll.current);
                replacedAll.current = false;
              }}
              onKeyDown={(event) => {
                onKeyDown(event);
              }}
              onFocus={() => {
                setFocused(true);
                setDismissed(processed);
              }}
              onBlur={() => setFocused(false)}
              className={cn('min-h-72 flex-1 resize-none', splitBoardInsetClassName, boardTextSize(small))}
            />
            )}
            {showSourceBoard ? (
              <div
                ref={sourceBoardRef}
                aria-hidden="true"
                // Over the field, which stays there for the keyboard and screenreaders. It takes
                // the field's (Card's) surface to cover its text, and its insets and size.
                className={cn(
                  'pointer-events-none absolute inset-0 overflow-hidden bg-surface-container-lowest whitespace-pre-wrap break-words text-on-surface',
                  splitBoardInsetClassName,
                  boardTextSize(small),
                )}
                // Escaped in `sourceBoardHtml`.
                dangerouslySetInnerHTML={{
                  __html: sourceBoardHtml(
                    unchanged ? buffer.source : buffer.lastSourceText,
                    unchanged ? splitIntoSentences(buffer.source.trim()) : buffer.sourceSentences,
                    activeSource,
                    hoveredSource,
                  ),
                }}
              />
            ) : null}
            {buffer.source || formatted ? null : (
              // The placeholder is drawn over the empty field, in the placeholder's colour.
              <div
                id={`${id}-hint`}
                className={cn(
                  'pointer-events-none absolute inset-x-0 top-0 grid gap-gutter text-outline',
                  splitBoardInsetClassName,
                  boardTextSize(false),
                )}
              >
                <p className="m-0">{t('translatorPlaceholder')}</p>
              </div>
            )}
            {buffer.source ? (
              <SplitBoardCorner>
                <IconAction
                  label={t('translatorClear')}
                  onClick={() => {
                    store.clearSource();
                    if (formatted) setFocusNext(true);
                    else textRef.current?.focus();
                  }}
                >
                  <XIcon aria-hidden="true" className="size-4" />
                </IconAction>
              </SplitBoardCorner>
            ) : null}
          </SplitBoardBody>
          <SplitBoardFooter>
            <Badge id={`${id}-count`} appearance="text" tone="neutral">
              {t('translatorCount')
                .replace('{length}', count(buffer.source.length))
                .replace('{max}', textMax.toLocaleString('de-DE'))}
            </Badge>
            <CopyButton
              text={buffer.source || undefined}
              whenEmpty="confirm"
              labels={copyLabels}
              onCopyError={() => toast.error(t('clipboardCopyFailed'))}
            />
          </SplitBoardFooter>
        </SplitBoardPane>
        <SplitBoardPane>
          <OutputBoard
            id={`${id}-result`}
            store={store}
            label={t(translating ? 'translatorResult' : 'translatorRephrased')}
            language={translating ? buffer.targetLang : buffer.sourceLang === 'auto' ? undefined : buffer.sourceLang}
            small={small}
            onSourceHover={setHoveredSource}
            onSourceActive={openSource}
          />
          <SplitBoardFooter>
            <Badge appearance="text" tone="neutral">
              {t('translatorResultCount').replace('{length}', count(target.length))}
            </Badge>
            <Stack direction="row" gap="sm" align="center">
              {target && translating ? (
                <IconAction
                  label={t('translatorImproveResult')}
                  onClick={() => store.improveTarget()}
                  disabled={state.loading}
                >
                  <WandSparklesIcon aria-hidden="true" className="size-4" />
                </IconAction>
              ) : null}
              {target && !translating ? (
                <IconAction
                  label={t('translatorTranslateResult')}
                  onClick={() => store.translateTarget()}
                  disabled={state.loading}
                >
                  <LanguagesIcon aria-hidden="true" className="size-4" />
                </IconAction>
              ) : null}
              <CopyButton
                text={store.outputText || undefined}
                whenEmpty="confirm"
                labels={copyLabels}
                onCopyError={() => toast.error(t('clipboardCopyFailed'))}
              />
            </Stack>
          </SplitBoardFooter>
        </SplitBoardPane>
      </SplitBoard>
      {error ? (
        <div role="alert" className="border-t border-outline-variant px-stack-md py-stack-sm">
          <Badge appearance="text" tone="error">
            {error}
          </Badge>
        </div>
      ) : null}
      {/* A bar across the foot of the card, edge to edge; the card's rounded corners clip it. */}
      {store.liveActive ? null : (
        <Button
          type="button"
          disabled={!canRun}
          aria-keyshortcuts="Control+Enter Meta+Enter"
          onClick={run}
          className="min-h-14 w-full rounded-none shadow-none"
        >
          {t(translating ? 'translatorTranslate' : 'translatorRephrase')}
        </Button>
      )}
    </Card>
  );
}
