import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import axios from 'axios';
import { SourcePanel } from './SourcePanel';
import { buildCitationModel } from '../../utils/sourceDisplay';
import type { SourceVersion } from '../../hooks/useSourceVersion';

vi.mock('axios');
vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => key, language: 'en' as const }),
}));
let version: SourceVersion | null = null;
let loading = false;
// The panel asks again on every action: `fresh` is what that second ask returns.
let fresh: SourceVersion | null | undefined;
vi.mock('../../hooks/useSourceVersion', () => ({
  useSourceVersion: () => ({ version, loading }),
  refreshSourceVersion: () => Promise.resolve(fresh === undefined ? version : fresh),
}));

// Oracle: Atlas#242 / migration 0111 — an answer cites the old copy's id.
// While the older library file exists that id reads as the cited version
// (marks and all); once it is gone the panel opens the copy that took its
// place, by that copy's own name, without marks; with no copy left it
// offers neither view nor download.
const sources = [{ index: 1, fileName: 'ordnung.pdf', fileId: 'old', content: 'Paragraf drei gilt.', score: 1, pages: [4] }];
const model = buildCitationModel('A [1].', sources);
const panel = () => {
  const onPdfOpen = vi.fn();
  const onPreviewSource = vi.fn();
  render(<SourcePanel target={{ messageKey: 'm', source: model.cited[0], passage: 0, focus: 'Paragraf drei' }} onClose={vi.fn()} onPassage={vi.fn()} onNavigate={vi.fn()}
    onPdfOpen={onPdfOpen} onPreviewSource={onPreviewSource} canPreview canDownload />);
  return { onPdfOpen, onPreviewSource };
};
const downloadedFrom = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'sourcePanelDownload' }));
  await waitFor(() => expect(axios.get).toHaveBeenCalled());
  return vi.mocked(axios.get).mock.calls[0][0] as string;
};

describe('SourcePanel and a replaced source', () => {
  beforeEach(() => {
    version = null; loading = false; fresh = undefined;
    vi.mocked(axios.get).mockReset().mockResolvedValue({ data: new Blob(['x']) });
    URL.createObjectURL = vi.fn(() => 'blob:x');
    URL.revokeObjectURL = vi.fn();
  });

  it('reads the old version under its own id, with marks, and offers the new one', async () => {
    version = { state: 'replaced', oldVersion: true, replacedBy: 'new', replacedByName: 'ordnung-2025.docx' };
    const { onPdfOpen, onPreviewSource } = panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionOld');
    fireEvent.click(screen.getByRole('button', { name: 'sourcePanelFullView' }));
    await waitFor(() => expect(onPdfOpen).toHaveBeenCalled());
    const [id, name, page, focus] = onPdfOpen.mock.calls[0];
    expect([id, name, page]).toEqual(['old', 'ordnung.pdf', 4]);
    expect(focus.pages).toEqual([4]);
    expect(focus.highlights.length).toBeGreaterThan(0);
    expect(focus.highlights.every((h: { page?: number }) => h.page === 4)).toBe(true);
    expect(await downloadedFrom()).toMatch(/\/api\/files\/old\/download$/);
    fireEvent.click(screen.getByRole('button', { name: 'sourceVersionOpenNew' }));
    expect(onPreviewSource).toHaveBeenCalledWith('new', 'ordnung-2025.docx');
  });

  it('opens the replacing copy by its own name and format, without marks, once the old version is gone', async () => {
    version = { state: 'replaced', oldVersion: false, replacedBy: 'new', replacedByName: 'ordnung-2025.docx', replacedByMime: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' };
    const { onPdfOpen, onPreviewSource } = panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionReplaced');
    fireEvent.click(screen.getByRole('button', { name: 'sourcePanelFullView' }));
    await waitFor(() => expect(onPreviewSource).toHaveBeenCalledWith('new', 'ordnung-2025.docx'));
    expect(onPdfOpen).not.toHaveBeenCalled();
    expect(await downloadedFrom()).toMatch(/\/api\/files\/new\/download$/);
  });

  it('follows a replace that finished while the panel was open', async () => {
    version = { state: 'current' };
    fresh = { state: 'replaced', oldVersion: false, replacedBy: 'new', replacedByName: 'ordnung-2025.pdf', replacedByMime: 'application/pdf' };
    const { onPdfOpen } = panel();
    fireEvent.click(screen.getByRole('button', { name: 'sourcePanelFullView' }));
    await waitFor(() => expect(onPdfOpen).toHaveBeenCalledWith('new', 'ordnung-2025.pdf', 1));
  });

  it('waits for the version before it offers anything to click', () => {
    loading = true;
    panel();
    expect(screen.getByRole('button', { name: 'sourcePanelFullView' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'sourcePanelDownload' })).toBeDisabled();
  });

  it('offers neither the full view nor the download when nothing is left', () => {
    version = { state: 'gone' };
    panel();
    expect(screen.getByRole('status')).toHaveTextContent('sourceVersionGone');
    expect(screen.queryByRole('button', { name: 'sourcePanelFullView' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'sourcePanelDownload' })).toBeNull();
  });

  it('keeps an empty status region for the current copy', () => {
    version = { state: 'current' };
    panel();
    expect(screen.getByRole('status')).toHaveTextContent('');
    expect(screen.getByRole('button', { name: 'sourcePanelFullView' })).toBeEnabled();
  });
});
