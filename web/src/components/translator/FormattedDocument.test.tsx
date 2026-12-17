import { useState } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render } from '@testing-library/react';
import { ThemeProvider } from '../../contexts/ThemeContext';
import { FormattedDocument } from './FormattedDocument';
import { detectFormat } from './textFormat';
import { renderFormatted } from './formatView';

/** The board as it uses the document: the format detected afresh from every text typed. */
function Board({ initial, onRaw }: { initial: string; onRaw: (raw: string) => void }) {
  const [raw, setRaw] = useState(initial);
  // Other parts of the page render each text too, which turns the renderer's small cache over.
  renderFormatted(raw, detectFormat(raw));
  return (
    <FormattedDocument
      raw={raw}
      format={detectFormat(raw)}
      small
      onChange={(next) => {
        setRaw(next);
        onRaw(next);
      }}
    />
  );
}

describe('FormattedDocument', () => {
  beforeEach(() => {
    // jsdom's own storage is not reliable on every Node: an in-memory one per test.
    const items = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => items.get(key) ?? null,
      setItem: (key: string, value: string) => void items.set(key, value),
      removeItem: (key: string) => void items.delete(key),
      clear: () => items.clear(),
      key: (index: number) => [...items.keys()][index] ?? null,
      get length() {
        return items.size;
      },
    });
  });

  it('keeps every keystroke and the run typed in, however many are typed', () => {
    let raw = '';
    const { container } = render(
      <ThemeProvider>
        <Board initial="<p>Start</p><p>Zweiter Absatz.</p>" onRaw={(next) => (raw = next)} />
      </ThemeProvider>,
    );
    const run = container.querySelector<HTMLElement>('[data-run="0"]')!;
    for (const digit of '12345678') {
      run.textContent += digit;
      fireEvent.input(run);
      // Not drawn again under the caret: the same element stays.
      expect(container.querySelector('[data-run="0"]')).toBe(run);
    }
    expect(raw).toBe('<p>Start12345678</p><p>Zweiter Absatz.</p>');
  });
});
