import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { SourceExcerpt } from './SourceExcerpt';

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => (key === 'sourceKeywordAsk' ? 'ask {keyword}' : key), language: 'de' as const }),
}));

const ARTICLE = '- Kategorie: Einstieg\n- Stichwörter: Startseite, RAG\n\n## Thema\n\nText.';

// Oracle: Atlas#353 follow-up — the metadata shows as a header (labels
// translated, category and keywords as chips that ask about them), not as a list.
describe('SourceExcerpt metadata header', () => {
  it('shows fields and keyword chips instead of the list', () => {
    const onKeyword = vi.fn();
    const { container } = render(<SourceExcerpt content={ARTICLE} metadata onKeyword={onKeyword} />);
    expect(screen.getByText('sourceMetaCategory')).toBeInTheDocument();
    expect(screen.getByText('Einstieg')).toBeInTheDocument();
    expect(container.querySelector('ul')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'ask RAG' }));
    expect(onKeyword).toHaveBeenCalledWith('RAG');
    fireEvent.click(screen.getByRole('button', { name: 'ask Einstieg' }));
    expect(onKeyword).toHaveBeenLastCalledWith('Einstieg');
  });

  it('renders plain chips without a handler', () => {
    render(<SourceExcerpt content={ARTICLE} metadata />);
    expect(screen.getByText('Startseite')).toBeInTheDocument();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('keeps the list as content when metadata is off', () => {
    const { container } = render(<SourceExcerpt content={ARTICLE} />);
    expect(container.querySelector('ul')).not.toBeNull();
  });
});

describe('SourceExcerpt metadata with a verified span inside it', () => {
  it('keeps the list as text so the mark shows', () => {
    const content = '- Kategorie: Einstieg\n- Beschreibung: Wichtiger Satz\n\nText.';
    const start = [...content].join('').indexOf('Wichtiger');
    const { container } = render(<SourceExcerpt content={content} metadata span={{ start, end: start + 'Wichtiger Satz'.length }} />);
    expect(container.querySelector('mark')?.textContent).toBe('Wichtiger Satz');
    expect(container.querySelector('dl')).toBeNull();
  });

  it('renders an unknown __proto__ label as text', () => {
    render(<SourceExcerpt content={'- Kategorie: A\n- __proto__: x\n\nT'} metadata />);
    expect(screen.getByText('__proto__')).toBeInTheDocument();
  });
});
