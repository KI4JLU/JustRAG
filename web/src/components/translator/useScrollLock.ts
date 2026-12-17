import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react';

/** How long after a wheel turn, a touch or a key a scroll still counts as the user's. */
const INTENT_MS = 400;

/** Whether `element` scrolls its content vertically. */
function scrolls(element: Element): element is HTMLElement {
  if (!(element instanceof HTMLElement) || element.scrollHeight <= element.clientHeight + 1) return false;
  if (element.tagName === 'TEXTAREA') return true;
  const { overflowY } = getComputedStyle(element);
  return overflowY === 'auto' || overflowY === 'scroll';
}

/** The element a pane's text scrolls in: the tallest visible one (the field, not a menu in it). */
function scrollerOf(pane: HTMLElement): HTMLElement | null {
  let best: HTMLElement | null = null;
  for (const element of pane.querySelectorAll('*')) {
    if (!scrolls(element) || element.offsetParent === null) continue;
    if (!best || element.clientHeight > best.clientHeight) best = element;
  }
  return best;
}

/** A pane and the attribute (as in `dataset`) its sentences carry the key they share with the other pane's. */
export interface ScrollPane {
  ref: RefObject<HTMLElement | null>;
  key: string;
}

/** The selector of elements with a `dataset` key: `sourceIndex` → `[data-source-index]`. */
const attribute = (key: string): string => `data-${key.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`)}`;

/** The top and bottom of all of a sentence's pieces that are shown in `scroller`. */
function extent(scroller: HTMLElement, key: string, value: string): { top: number; bottom: number } | null {
  let top = Infinity;
  let bottom = -Infinity;
  for (const piece of scroller.querySelectorAll(`[${attribute(key)}="${CSS.escape(value)}"]`)) {
    for (const rect of piece.getClientRects()) {
      top = Math.min(top, rect.top);
      bottom = Math.max(bottom, rect.bottom);
    }
  }
  return top < bottom ? { top, bottom } : null;
}

/**
 * Where `target` should scroll to follow `source`: the sentence on the line `line` (on screen) of
 * `source` is put on the same line of `target`, as far into it as the source is into its own. So
 * the lines stay level as they were lined up (by a click on a sentence), however long each
 * language writes. `null`: no sentence to follow.
 */
function anchoredTop(source: HTMLElement, sourceKey: string, target: HTMLElement, targetKey: string, line: number): number | null {
  const top = line;
  let found: HTMLElement | null = null;
  for (const piece of source.querySelectorAll<HTMLElement>(`[${attribute(sourceKey)}]`)) {
    const rects = piece.getClientRects();
    if (rects.length > 0 && rects[rects.length - 1].bottom > top) {
      found = piece;
      break;
    }
  }
  const value = found?.dataset[sourceKey];
  if (value === undefined) return null;
  const own = extent(source, sourceKey, value);
  const other = extent(target, targetKey, value);
  if (!own || !other) return null;
  const into = Math.min(1, Math.max(0, (top - own.top) / (own.bottom - own.top)));
  return target.scrollTop + other.top + into * (other.bottom - other.top) - line;
}

/**
 * Scrolls the two panes together: when the user scrolls the text of one, the other follows. Where
 * both sides mark their sentences (`ScrollPane.key`), the sentence at the top of one is kept at the
 * top of the other, so a passage lined up by a click stays lined up; otherwise the other side
 * follows to the same share of its length. Each side reaches its start and end with the other.
 * Only the user's scrolling is followed — a wheel, a touch, a key or a drag of the scrollbar — so
 * a scroll the app makes (lining up an opened sentence) and the follower's own scroll do not echo.
 */
export function useScrollLock(
  enabled: boolean,
  panes: readonly [ScrollPane, ScrollPane],
  /** The line (on screen) a sentence was last lined up on; the sides stay level there. Kept once set. */
  alignedAt?: number | null,
): void {
  const [{ ref: first, key: firstKey }, { ref: second, key: secondKey }] = panes;
  const line = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (alignedAt !== null && alignedAt !== undefined) line.current = alignedAt;
  }, [alignedAt]);
  useEffect(() => {
    const a = first.current;
    const b = second.current;
    if (!enabled || !a || !b) return;
    const intent = new Map<HTMLElement, number>();
    const pressed = new Set<HTMLElement>();
    const scroller = new Map<HTMLElement, HTMLElement | null>();
    const cleanups: (() => void)[] = [];

    const follower = (pane: HTMLElement): HTMLElement | null => {
      const cached = scroller.get(pane);
      if (cached && cached.isConnected && pane.contains(cached) && scrolls(cached) && cached.offsetParent !== null) return cached;
      const found = scrollerOf(pane);
      scroller.set(pane, found);
      return found;
    };

    for (const [pane, other, ownKey, otherKey] of [
      [a, b, firstKey, secondKey],
      [b, a, secondKey, firstKey],
    ] as const) {
      const mark = (): void => {
        intent.set(pane, performance.now());
      };
      const press = (): void => {
        pressed.add(pane);
        mark();
      };
      const release = (): void => {
        if (pressed.delete(pane)) mark();
      };
      const onScroll = (event: Event): void => {
        const source = event.target;
        if (!(source instanceof HTMLElement) || !scrolls(source)) return;
        const own = pressed.has(pane) || performance.now() - (intent.get(pane) ?? -Infinity) < INTENT_MS;
        if (!own) return;
        scroller.set(pane, source);
        const target = follower(other);
        if (!target) return;
        // The other side's scroll is this one's echo, not its own move.
        intent.delete(other);
        const range = source.scrollHeight - source.clientHeight;
        const targetRange = target.scrollHeight - target.clientHeight;
        // The ends meet: at the start or end of one side, the other is at its own.
        if (source.scrollTop <= 0) target.scrollTop = 0;
        else if (source.scrollTop >= range - 1) target.scrollTop = targetRange;
        else {
          // Where a sentence was lined up, else the middle of the field.
          const box = source.getBoundingClientRect();
          const at = line.current !== null && line.current > box.top && line.current < box.bottom ? line.current : box.top + box.height / 2;
          const anchored = anchoredTop(source, ownKey, target, otherKey, at);
          target.scrollTop = anchored ?? (source.scrollTop / Math.max(1, range)) * targetRange;
        }
      };
      pane.addEventListener('wheel', mark, { passive: true });
      pane.addEventListener('touchmove', mark, { passive: true });
      pane.addEventListener('keydown', mark);
      pane.addEventListener('pointerdown', press);
      window.addEventListener('pointerup', release);
      // A touch the browser takes over for scrolling ends in a cancel, not an up.
      window.addEventListener('pointercancel', release);
      // Scroll events do not bubble: caught on the way down instead.
      pane.addEventListener('scroll', onScroll, { capture: true, passive: true });
      cleanups.push(() => {
        pane.removeEventListener('wheel', mark);
        pane.removeEventListener('touchmove', mark);
        pane.removeEventListener('keydown', mark);
        pane.removeEventListener('pointerdown', press);
        window.removeEventListener('pointerup', release);
        window.removeEventListener('pointercancel', release);
        pane.removeEventListener('scroll', onScroll, { capture: true });
      });
    }
    return () => cleanups.forEach((cleanup) => cleanup());
  }, [enabled, first, second, firstKey, secondKey]);
}
