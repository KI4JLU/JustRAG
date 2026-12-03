import { useEffect, useRef, useState, type SyntheticEvent } from 'react';
import { ArrowLeftRightIcon, LanguagesIcon, WandSparklesIcon, XIcon } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import {
  Badge, Button, Card, cn, CopyButton, IconAction, Label, MarkdownField, SplitBoard, SplitBoardBody, SplitBoardCorner,
  SplitBoardFooter, SplitBoardPane, splitBoardContentClassName, splitBoardInsetClassName, Stack, Textarea,
} from '@ki4jlu/design-system';
import { useToast } from '../../contexts/ToastContext';
import { boardTextSize, sourceBoardHtml } from './boardHtml';
import { LanguageMenu } from './LanguageMenu';
import { isTranslateShortcut, textErrorMessage } from './languages';
import { OutputBoard } from './OutputBoard';
import { splitIntoSentences } from './sentences';
import type { TranslatorStore } from './translatorStore';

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
  const { t } = useTheme();
  const toast = useToast();
  const copyLabels = { copy: t('translatorCopy'), copied: t('translatorCopied') };
  const state = store.getState();
  const mode = store.textMode;
  const buffer = store.buffer;
  const translating = mode === 'translate';
  const textRef = useRef<HTMLTextAreaElement>(null);
  const replacedAll = useRef(false);
  const [focused, setFocused] = useState(false);
  // Formatting on: the source is a markdown field, written and read formatted. It keeps its own
  // document after it was mounted, so a change of the text that did not come from it (clear, swap,
  // a result taken into the source) is loaded by mounting it afresh.
  const formatted = state.formatted;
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
                onPasteCapture={markReplacingAll}
                onChange={(markdown) => {
                  setEmitted(markdown);
                  store.setSource(markdown, replacedAll.current);
                  replacedAll.current = false;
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
            onSourceActive={setActiveSource}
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
          className="min-h-14 w-full rounded-none shadow-none active:scale-100"
        >
          {t(translating ? 'translatorTranslate' : 'translatorRephrase')}
        </Button>
      )}
    </Card>
  );
}
