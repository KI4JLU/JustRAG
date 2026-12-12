import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { SourceExcerpt } from './SourceExcerpt';

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => (key === 'sourceKeywordAsk' ? 'ask {keyword}' : key), language: 'de' as const }),
}));

const ARTICLE = '- Kategorie: Einstieg\n- Stichwörter: Startseite, RAG\n\n## Thema\n\nText.';

// Oracle: Atlas#353 follow-up — the metadata shows as a header (labels
// translated, keywords as chips that ask about the keyword), not as a list.
describe('SourceExcerpt metadata header', () => {
  it('shows fields and keyword chips instead of the list', () => {
    const onKeyword = vi.fn();
    const { container } = render(<SourceExcerpt content={ARTICLE} metadata onKeyword={onKeyword} />);
    expect(screen.getByText('sourceMetaCategory')).toBeInTheDocument();
    expect(screen.getByText('Einstieg')).toBeInTheDocument();
    expect(container.querySelector('ul')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'ask RAG' }));
    expect(onKeyword).toHaveBeenCalledWith('RAG');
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
