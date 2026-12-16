import { useRef } from 'react';
import { fireEvent, render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useScrollLock } from './useScrollLock';

/** A pane with a field of `content` px in a 100 px window (jsdom lays nothing out). */
function Pane({ paneRef, content, testId }: { paneRef: React.RefObject<HTMLDivElement | null>; content: number; testId: string }) {
  return (
    <div ref={paneRef}>
      <div
        data-testid={testId}
        style={{ overflowY: 'auto' }}
        ref={(element) => {
          if (!element) return;
          Object.defineProperty(element, 'scrollHeight', { configurable: true, value: content });
          Object.defineProperty(element, 'clientHeight', { configurable: true, value: 100 });
          Object.defineProperty(element, 'offsetParent', { configurable: true, value: document.body });
        }}
      />
    </div>
  );
}

function Board({ locked }: { locked: boolean }) {
  const a = useRef<HTMLDivElement>(null);
  const b = useRef<HTMLDivElement>(null);
  useScrollLock(locked, [{ ref: a, key: 'index' }, { ref: b, key: 'sourceIndex' }]);
  return (
    <>
      <Pane paneRef={a} content={1100} testId="source" />
      <Pane paneRef={b} content={2100} testId="result" />
    </>
  );
}

describe('useScrollLock', () => {
  it('scrolls the other side to the same share when the user scrolls one', () => {
    const { getByTestId } = render(<Board locked />);
    const source = getByTestId('source');
    const result = getByTestId('result');
    fireEvent.wheel(source);
    source.scrollTop = 500;
    fireEvent.scroll(source);
    expect(result.scrollTop).toBe(1000);
  });

  it('does not follow a scroll the user did not make, nor anything while unlocked', () => {
    const { getByTestId, rerender } = render(<Board locked />);
    const source = getByTestId('source');
    const result = getByTestId('result');
    source.scrollTop = 500;
    fireEvent.scroll(source);
    expect(result.scrollTop).toBe(0);
    rerender(<Board locked={false} />);
    fireEvent.wheel(source);
    fireEvent.scroll(source);
    expect(result.scrollTop).toBe(0);
  });
});

describe('useScrollLock with sentences', () => {
  /** A sentence `key=value` at `top` px of its field, 50 px tall, shown from the field's scroll position. */
  function sentence(field: HTMLElement, key: string, value: string, top: number): void {
    const element = document.createElement('span');
    element.setAttribute(key, value);
    element.getClientRects = () => [new DOMRect(0, top - field.scrollTop, 100, 50)] as unknown as DOMRectList;
    field.append(element);
  }

  it('keeps the sentence at the top of one side at the top of the other', () => {
    const { getByTestId } = render(<Board locked />);
    const source = getByTestId('source');
    const result = getByTestId('result');
    source.getBoundingClientRect = () => new DOMRect(0, 0, 100, 100);
    result.getBoundingClientRect = () => new DOMRect(0, 0, 100, 100);
    sentence(source, 'data-index', '0', 0);
    sentence(source, 'data-index', '1', 300);
    sentence(result, 'data-source-index', '0', 0);
    sentence(result, 'data-source-index', '1', 900);
    fireEvent.wheel(source);
    // The middle of the field (50 px) halfway into source sentence 1: so is its result sentence.
    source.scrollTop = 275;
    fireEvent.scroll(source);
    expect(result.scrollTop).toBe(875);
  });
});
