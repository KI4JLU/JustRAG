import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { SourcePanel } from './SourcePanel';
import { buildCitationModel } from '../../utils/sourceDisplay';
import type { SourceVersion } from '../../hooks/useSourceVersion';

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => key, language: 'en' as const }),
}));
let version: SourceVersion | null = null;
vi.mock('../../hooks/useSourceVersion', () => ({ useSourceVersion: () => version }));

// Oracle: Atlas#242 / migration 0111 — an answer cites the old copy's id.
// While the older library file exists that id reads as the cited version
// (marks and all); once it is gone the panel opens the copy that took its
// place, without marks; with no copy left it offers neither view nor download.
const sources = [{ index: 1, fileName: 'ordnung.pdf', fileId: 'old', content: 'Paragraf drei.', score: 1, pages: [4] }];
const model = buildCitationModel('A [1].', sources);
const panel = (onPdfOpen = vi.fn(), onPreviewSource = vi.fn()) => {
  render(<SourcePanel target={{ messageKey: 'm', source: model.cited[0], passage: 0 }} onClose={vi.fn()} onPassage={vi.fn()} onNavigate={vi.fn()}
    onPdfOpen={onPdfOpen} onPreviewSource={onPreviewSource} canPreview canDownload />);
  return { onPdfOpen, onPreviewSource };
};

describe('SourcePanel and a replaced source', () => {
  beforeEach(() => { version = null; });

  it('reads the old version under its own id, with marks, and offers the new one', () => {
    version = { state: 'replaced', oldVersion: true, replacedBy: 'new' };
    const { onPdfOpen, onPreviewSource } = panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionOld');
    fireEvent.click(screen.getByRole('button', { name: 'sourcePanelFullView' }));
    expect(onPdfOpen).toHaveBeenCalledWith('old', 'ordnung.pdf', 4, expect.objectContaining({ pages: [4] }));
    fireEvent.click(screen.getByRole('button', { name: 'sourceVersionOpenNew' }));
    expect(onPreviewSource).toHaveBeenCalledWith('new', 'ordnung.pdf');
  });

  it('opens the copy that took its place without marks once the old version is gone', () => {
    version = { state: 'replaced', oldVersion: false, replacedBy: 'new' };
    const { onPdfOpen } = panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionReplaced');
    fireEvent.click(screen.getByRole('button', { name: 'sourcePanelFullView' }));
    expect(onPdfOpen).toHaveBeenCalledWith('new', 'ordnung.pdf', 1);
    expect(screen.getByRole('button', { name: 'sourcePanelDownload' })).toBeEnabled();
  });

  it('offers neither the full view nor the download when nothing is left', () => {
    version = { state: 'gone' };
    panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionGone');
    expect(screen.queryByRole('button', { name: 'sourcePanelFullView' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'sourcePanelDownload' })).toBeNull();
  });

  it('shows no notice for the current copy', () => {
    version = { state: 'current' };
    panel();
    expect(screen.queryByRole('status')).toBeNull();
    expect(screen.getByRole('button', { name: 'sourcePanelFullView' })).toBeEnabled();
  });
});
