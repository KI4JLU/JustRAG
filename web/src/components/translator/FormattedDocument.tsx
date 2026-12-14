import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentProps } from 'react';
import { createPortal } from 'react-dom';
import { Badge, markdownVariants, SplitBoardContent } from '@ki4jlu/design-system';
import { Image as ImageIcon } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { applyRunEdits, renderFormatted } from './formatView';
import { markSentences, remapSentences } from './formatSentences';
import { katexReady, loadKatex } from './formatLatex';
import type { TextFormat } from './textFormat';

interface FormattedDocumentProps extends Omit<ComponentProps<typeof SplitBoardContent>, 'children' | 'onChange'> {
  /** The raw text: HTML, LaTeX or code. */
  raw: string;
  format: TextFormat;
  /** Text size, in step with the board's. */
  small: boolean;
  /** The language of the text, for spelling and hyphenation. */
  language?: string;
  /** Editable: each piece of readable text can be typed in; `onChange` gets the raw text with the edit. */
  onChange?: (raw: string) => void;
  /**
   * The sentences of the raw text, marked in the document as `[data-index]` spans so a sentence can
   * be pointed at, opened and lined up with the other side. `null`: not marked.
   */
  sentences?: readonly string[] | null;
  /** Classes of a marked sentence. */
  sentenceClassName?: string;
  /** The result: which source sentence each sentence comes from (`null`: the same index); words are marked too. */
  mapping?: readonly number[] | null;
  /** The sentence shown as opened (`data-active`). */
  active?: number | null;
  /** The word of the opened sentence the menu is on (its token index), shown as opened too. */
  activeToken?: number | null;
  /** The sentence shown as pointed at (`data-marked`). */
  marked?: number | null;
  /** Where on screen the opened sentence should start: the document scrolls it there. */
  alignTop?: number | null;
  /** Scroll to the opened sentence (`alignTop`, or into view without one): the source, opened from the result. */
  alignSentences?: boolean;
}

/** Whether the browser edits plain text only (no pasted formatting, Enter as a line break we can refuse). */
const PLAINTEXT_ONLY = typeof document !== 'undefined' && (() => {
  const probe = document.createElement('span');
  probe.contentEditable = 'plaintext-only';
  return probe.contentEditable === 'plaintext-only';
})();

/** How an editable piece of text looks: it shows itself as one on hover and focus. */
const EDITABLE_RUN = ['rounded-DEFAULT', 'outline-none', 'hover:bg-surface-container-high', 'focus:bg-secondary-container', 'focus:text-on-secondary-container'];

/**
 * A text in a format (HTML, LaTeX, code) shown formatted, in the place of its plain field. With
 * `onChange` the readable text in it can be edited, piece by piece; the markup, commands and code
 * around it cannot. The document is drawn once per text from outside: typing in it changes the
 * raw text but does not redraw it, so the caret stays where it is.
 */
export const FormattedDocument = memo(function FormattedDocument({
  raw, format, small, language, onChange, sentences = null, sentenceClassName = '', mapping, active = null, activeToken = null, marked = null,
  alignTop = null, alignSentences = false, className, onBlur, ...region
}: FormattedDocumentProps) {
  const { t } = useTheme();
  const ref = useRef<HTMLDivElement>(null);
  const editable = !!onChange;
  // The image placeholders of the drawn document, filled by portals.
  const [images, setImages] = useState<HTMLElement[]>([]);
  const [katex, setKatex] = useState(katexReady);
  // KaTeX arrived while the document was typed in: drawn with it once focus leaves.
  const katexWaiting = useRef(false);
  useEffect(() => {
    if (format.kind !== 'latex' || katex) return;
    let live = true;
    void loadKatex().then(() => {
      if (!live) return;
      if (ref.current?.contains(document.activeElement)) {
        katexWaiting.current = true;
        behind.current = true;
      } else {
        // Drawn from the text as typed so far, not as it was first drawn.
        setTexts((current) => ({ ...current, shown: current.emitted }));
        setKatex(true);
      }
    });
    return () => {
      live = false;
    };
  }, [format.kind, katex]);

  // `shown`: the raw text the document was drawn from; `emitted`: the last one handed out by typing.
  const [texts, setTexts] = useState({ shown: raw, emitted: raw });
  if (raw !== texts.emitted) setTexts({ shown: raw, emitted: raw });
  // The format the document is drawn in. Detection hands out a new object for every text typed,
  // and may name another language as code is typed: compared by what it is, and taken up once the
  // document is not typed in.
  const [drawnFormat, setDrawnFormat] = useState(format);
  const latestFormat = useRef(format);
  const formatKey = keyOf(format);
  const rendered = useMemo(
    () => renderFormatted(texts.shown, drawnFormat),
    // KaTeX arriving draws the math.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [texts.shown, drawnFormat, katex],
  );

  // The sentences are marked when the document is drawn; read from here, so a new list alone
  // (every keystroke in the source) does not redraw it under the caret.
  const marks = useRef({ sentences, sentenceClassName, mapping });
  useLayoutEffect(() => {
    marks.current = { sentences, sentenceClassName, mapping };
  });
  // The sentences the document was last marked with, and whether that is behind.
  const markedWith = useRef<string | null>(null);
  const behind = useRef(false);
  const [drawn, setDrawn] = useState(0);
  // The runs typed in since the document was drawn, with their text.
  const edits = useRef(new Map<number, string>());

  useLayoutEffect(() => {
    const root = ref.current;
    if (!root) return;
    root.innerHTML = rendered.html;
    edits.current = new Map();
    setImages([...root.querySelectorAll<HTMLElement>('[data-image]')]);
    const { sentences: list, sentenceClassName: classes, mapping: map } = marks.current;
    markedWith.current = null;
    behind.current = false;
    if (list && list.length > 0 && texts.shown.includes(list.join(''))) {
      markSentences(root, texts.shown, rendered.runs, {
        sentences: list,
        className: classes,
        mapping: map === undefined ? undefined : map,
        words: map !== undefined,
      });
      markedWith.current = list.join('');
    }
    if (!editable) return;
    for (const span of root.querySelectorAll<HTMLElement>('[data-run]')) {
      span.contentEditable = PLAINTEXT_ONLY ? 'plaintext-only' : 'true';
      span.spellcheck = true;
      span.classList.add(...EDITABLE_RUN);
    }
    // `texts.shown` comes with `rendered`.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rendered, editable, drawn]);

  // Other sentences: drawn again from the raw text as it is now, but not under the caret; then once focus leaves.
  const redraw = (): void => {
    behind.current = false;
    if (keyOf(latestFormat.current) !== keyOf(drawnFormat)) setDrawnFormat(latestFormat.current);
    if (katexWaiting.current) {
      katexWaiting.current = false;
      setKatex(true);
    }
    if (texts.shown !== texts.emitted) setTexts((current) => ({ ...current, shown: current.emitted }));
    else setDrawn((count) => count + 1);
  };
  useEffect(() => {
    latestFormat.current = format;
    if (formatKey === keyOf(drawnFormat)) return;
    if (ref.current?.contains(document.activeElement)) behind.current = true;
    else redraw();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [formatKey]);
  const sentenceKey = sentences && sentences.length > 0 ? sentences.join('') : null;
  useEffect(() => {
    if (sentenceKey === markedWith.current) return;
    if (ref.current?.contains(document.activeElement)) behind.current = true;
    else redraw();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sentenceKey]);

  useLayoutEffect(() => {
    const root = ref.current;
    if (root && mapping !== undefined && markedWith.current !== null) remapSentences(root, mapping);
  }, [mapping, rendered, drawn]);

  useLayoutEffect(() => {
    const root = ref.current;
    if (!root) return;
    for (const element of root.querySelectorAll<HTMLElement>('[data-active], [data-marked]')) {
      delete element.dataset.active;
      delete element.dataset.marked;
    }
    if (active !== null) root.querySelectorAll<HTMLElement>(`[data-index="${active}"]`).forEach((element) => (element.dataset.active = 'true'));
    if (active !== null && activeToken !== null) {
      // A word has its own token index once in its sentence, which may lie in several runs.
      const word = root.querySelector<HTMLElement>(`[data-index="${active}"] .word-item[data-token-index="${activeToken}"]`);
      if (word) word.dataset.active = 'true';
    }
    if (marked !== null) root.querySelectorAll<HTMLElement>(`[data-index="${marked}"]`).forEach((element) => (element.dataset.marked = 'true'));
  }, [active, activeToken, marked, rendered, drawn]);

  // The opened sentence lines up with the one it was opened from, on the other side; without a
  // line to line up with, it comes into view when it is not.
  useEffect(() => {
    const root = ref.current;
    if (!root || active === null || !alignSentences) return;
    const sentence = root.querySelector<HTMLElement>(`[data-index="${active}"]`);
    const scroller = scrollParent(root);
    if (!sentence || !scroller) return;
    const box = scroller.getBoundingClientRect();
    const own = sentence.getBoundingClientRect();
    let target: number;
    if (alignTop !== null) target = scroller.scrollTop + own.top - alignTop;
    else if (own.top >= box.top && own.top < box.bottom - own.height / 2) return;
    else target = scroller.scrollTop + own.top - box.top;
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
    scroller.scrollTo({
      top: Math.min(scroller.scrollHeight - scroller.clientHeight, Math.max(0, target)),
      behavior: reduced ? 'auto' : 'smooth',
    });
  }, [active, alignTop, alignSentences]);

  const handlers = editable
    ? {
        onInput: (event: React.FormEvent<HTMLDivElement>) => {
          const root = ref.current;
          if (!root || !onChange) return;
          // The run typed in is the editing host; only it is read, not every run of a long document.
          const run = (event.target as HTMLElement).closest?.<HTMLElement>('[data-run]');
          const typed = run && root.contains(run) ? [run] : root.querySelectorAll<HTMLElement>('[data-run]');
          for (const span of typed) edits.current.set(Number(span.dataset.run), span.textContent ?? '');
          const next = applyRunEdits(texts.shown, rendered.runs, edits.current);
          setTexts((current) => ({ ...current, emitted: next }));
          onChange(next);
        },
        onBeforeInput: (event: React.FormEvent<HTMLDivElement>) => {
          const input = event.nativeEvent as InputEvent;
          // A piece of text stays one piece: a new paragraph or line would have to be markup.
          if (input.inputType === 'insertParagraph' || input.inputType === 'insertLineBreak') event.preventDefault();
        },
        onPaste: (event: React.ClipboardEvent<HTMLDivElement>) => {
          // Pasted formatting would not survive in the raw text; its words do, on one line.
          event.preventDefault();
          const text = event.clipboardData.getData('text/plain').replace(/\s*\n\s*/g, ' ');
          document.execCommand('insertText', false, text);
        },
        onKeyDown: (event: React.KeyboardEvent<HTMLDivElement>) => {
          if (event.key === 'Enter' && !event.metaKey && !event.ctrlKey) event.preventDefault();
        },
      }
    : {};

  return (
    <SplitBoardContent
      lang={language}
      dir="auto"
      className={className}
      onBlur={(event) => {
        onBlur?.(event);
        if (behind.current && !event.currentTarget.contains(event.relatedTarget as Node | null)) redraw();
      }}
      {...region}
    >
      <div
        ref={ref}
        className={markdownVariants({ size: small ? 'default' : 'lg' })}
        // A link in a pasted page or document leads nowhere from here.
        onClickCapture={(event) => {
          if ((event.target as HTMLElement).closest('a')) event.preventDefault();
        }}
        {...handlers}
      />
      {images.map((slot, index) =>
        createPortal(
          <Badge appearance="filled" tone="neutral" className="align-middle">
            <ImageIcon aria-hidden />
            {slot.dataset.image ? `${t('translatorImage')} · ${slot.dataset.image}` : t('translatorImage')}
          </Badge>,
          slot,
          index,
        ),
      )}
    </SplitBoardContent>
  );
});

/** The element `element` scrolls in. */
function scrollParent(element: HTMLElement): HTMLElement | null {
  for (let node = element.parentElement; node; node = node.parentElement) {
    const { overflowY } = getComputedStyle(node);
    if ((overflowY === 'auto' || overflowY === 'scroll') && node.scrollHeight > node.clientHeight) return node;
  }
  return null;
}

/** A format by what it is, for comparing two detections. */
function keyOf(format: TextFormat): string {
  return format.kind === 'code' ? `code:${format.language}` : format.kind === 'html' ? `html:${format.xml}` : format.kind;
}
