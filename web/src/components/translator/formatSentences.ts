import { decodeEntities } from './languageSample';
import { sentenceTokens } from './sentences';
import type { TextRun } from './formatRuns';
import { BOARD_CLASSES } from './boardHtml';

/** A word as the sentence tools count one. */
const WORD = /[\p{L}\p{N}\p{M}_]+(?:[-.'’][\p{L}\p{N}\p{M}_]+)*/gu;

interface MarkOptions {
  /** The sentences of the raw text; joined they are the raw text, perhaps without its outer whitespace. */
  sentences: readonly string[];
  /** Classes of a sentence's piece. */
  className: string;
  /** Which source sentence each one comes from (`-1`: none); `null`: the same index. Leave out on the source. */
  mapping?: readonly number[] | null;
  /** Each word a `.word-item` with its token index in the sentence, for the word suggestions. */
  words?: boolean;
}

/** The piece of a run's shown text that belongs to one sentence. */
interface Piece {
  sentence: number;
  text: string;
  /** Where the piece starts in the run's shown text. */
  at: number;
}

/**
 * Marks the sentences in a drawn document: the shown text of each run is split where a sentence of
 * the raw text ends, and each piece becomes a `.sentence-item` span with `data-index` (and
 * `data-source-index`) inside the run's span, which keeps its own text. A sentence that spans
 * several runs (a paragraph with a bold word) has a piece in each. The shown text is decoded, so
 * a sentence's end is found by its last word; where that fails the rest of the run stays with the
 * sentence it started in.
 */
export function markSentences(root: HTMLElement, raw: string, runs: readonly TextRun[], options: MarkOptions): void {
  const { sentences, className, mapping, words } = options;
  const joined = sentences.join('');
  const base = joined ? raw.indexOf(joined) : -1;
  if (base < 0) return;
  const starts: number[] = [];
  let at = base;
  for (const sentence of sentences) {
    starts.push(at);
    at += sentence.length;
  }
  const sentenceAt = (offset: number): number => {
    let low = 0;
    let high = starts.length - 1;
    while (low < high) {
      const middle = (low + high + 1) >> 1;
      if (starts[middle] <= offset) low = middle;
      else high = middle - 1;
    }
    return low;
  };
  // Each sentence's tokens with their offsets in the raw text: the tokens are the whole sentence, in order.
  const tokens = new Map<number, { list: string[]; offsets: number[] }>();
  const tokensOf = (sentence: number) => {
    let known = tokens.get(sentence);
    if (!known) {
      const list = sentenceTokens(sentences[sentence] ?? '');
      const offsets: number[] = [];
      let offset = starts[sentence] ?? 0;
      for (const token of list) {
        offsets.push(offset);
        offset += token.length;
      }
      known = { list, offsets };
      tokens.set(sentence, known);
    }
    return known;
  };
  /** The first index whose offset is at least `offset`. */
  const firstFrom = (offsets: readonly number[], offset: number): number => {
    let low = 0;
    let high = offsets.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (offsets[middle] < offset) low = middle + 1;
      else high = middle;
    }
    return low;
  };

  for (const span of root.querySelectorAll<HTMLElement>('[data-run]')) {
    const run = runs[Number(span.dataset.run)];
    if (!run) continue;
    const shown = span.textContent ?? '';
    const pieces: Piece[] = [];
    let sentence = sentenceAt(run.start);
    let cursor = 0;
    while (sentence + 1 < starts.length && starts[sentence + 1] < run.end) {
      const boundary = starts[sentence + 1];
      // Only this sentence's part of the run: a long paragraph is not split from its start again and again.
      const last = raw.slice(Math.max(run.start, starts[sentence]), boundary).trimEnd().split(/\s+/).pop() ?? '';
      const found = last ? shown.indexOf(decodeEntities(last), cursor) : -1;
      if (found < 0) break;
      let split = found + decodeEntities(last).length;
      while (split < shown.length && /\s/.test(shown[split])) split++;
      pieces.push({ sentence, text: shown.slice(cursor, split), at: cursor });
      cursor = split;
      sentence++;
    }
    pieces.push({ sentence, text: shown.slice(cursor), at: cursor });
    // A word is tied to its token only where the run shows its raw characters as they are: then a
    // word's place in the run is its place in the raw text. Decoded text (`caf&eacute;`) has none.
    const literal = shown === raw.slice(run.start, run.end);

    span.replaceChildren(
      ...pieces
        .filter((piece) => piece.text)
        .map((piece) => {
          const element = document.createElement('span');
          element.className = className;
          element.dataset.index = String(piece.sentence);
          if (mapping !== undefined) {
            const source = mapping ? mapping[piece.sentence] : piece.sentence;
            if (source !== undefined && source !== -1) element.dataset.sourceIndex = String(source);
          }
          if (!words) {
            element.textContent = piece.text;
            return element;
          }
          const { list, offsets } = tokensOf(piece.sentence);
          let from = 0;
          for (const match of piece.text.matchAll(WORD)) {
            element.append(piece.text.slice(from, match.index));
            const word = document.createElement('span');
            word.className = BOARD_CLASSES.word;
            word.textContent = match[0];
            // The token at the word's own raw offset: in code, the word of a string is not the
            // identifier of the same name before it.
            if (literal) {
              const offset = run.start + piece.at + match.index;
              const index = firstFrom(offsets, offset);
              if (offsets[index] === offset && list[index] === match[0]) word.dataset.tokenIndex = String(index);
            }
            element.append(word);
            from = match.index + match[0].length;
          }
          element.append(piece.text.slice(from));
          return element;
        }),
    );
  }
}

/** Sets the source sentence of each marked sentence again, after the mapping changed. */
export function remapSentences(root: HTMLElement, mapping: readonly number[] | null): void {
  for (const element of root.querySelectorAll<HTMLElement>('.sentence-item[data-index]')) {
    const index = Number(element.dataset.index);
    const source = mapping ? mapping[index] : index;
    if (source !== undefined && source !== -1) element.dataset.sourceIndex = String(source);
    else delete element.dataset.sourceIndex;
  }
}
