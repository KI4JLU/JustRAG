import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionSampleExportView } from './TranscriptionSampleExportView';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi } from '../components/transcription/fakeApi';
import { translations } from '../i18n/translations';

vi.mock('../api', () => ({ API_BASE_URL: '' }));
// What „Verlauf" holds decides whether the example shows at all: a test sets it.
const history: { transcripts: { id: string; name: string; updatedAt: string; pinned: boolean; unread: boolean }[] } = { transcripts: [] };
vi.mock('../components/transcription/transcriptionHistory', () => ({
  useTranscriptionHistorySource: vi.fn(),
  useTranscriptionHistory: () => ({ state: { status: 'ready', transcripts: history.transcripts }, retry: () => {} }),
  markTranscriptRead: vi.fn(),
}));
// The shell is the subject of its own tests; here the page is.
vi.mock('../components/shell/AppChrome', () => ({
  AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
const german = (key: string): string => (translations as Record<string, { de: string }>)[key]?.de ?? key;
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ t: german, language: 'de' }) }));
vi.mock('../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }) }));
const showConfirm = vi.fn(async () => true);
vi.mock('../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm }) }));
const onViewTranscription = vi.fn();
const onOpenTranscriptionResult = vi.fn();
vi.mock('../contexts/AppNavContext', () => ({ useAppNav: () => ({ onViewTranscription, onOpenTranscriptionResult }) }));

/*
 * „Export" before the user has a transcript. ORACLE: the Atlas proposal's export with „Beispielinhalt"
 * (screenshot of 16.12.2026): the page's description, the notice with „Audio hinzufügen", „Vorschau ·
 * Zusammenfassung (Beispiel)", the template, „Noch keine Zusammenfassung" with „Beispiel-Zusammenfassung
 * erstellen", and „Herunterladen ist möglich, sobald ein Transkript existiert" beside a download that is off.
 */

function renderView(api = createFakeApi({ stepMs: 10, summaryMs: 50 })) {
  return render(<TranscriptionSampleExportView api={api} />);
}

/** The server as it is today: it cannot summarise the example yet. */
function apiWithoutSampleSummary() {
  return { ...createFakeApi({ stepMs: 10 }), createSampleSummary: undefined };
}

beforeEach(() => {
  vi.clearAllMocks();
  resetTranscriptionConfig();
  history.transcripts = [];
});

describe('TranscriptionSampleExportView', () => {
  it('shows the export on the example, said as such, with the way to the own audio', async () => {
    renderView();
    expect(await screen.findByText('Exportiere das Transkript als Zusammenfassung, Volltext, Untertitel oder Rohdaten.')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Export' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: 'Vorschau' })).toBeDisabled();
    expect(screen.getByText('Beispielinhalt.')).toBeInTheDocument();
    expect(screen.getByText(/Du hast noch keine Audiodatei, darum zeigt die Vorschau ein Beispieltranskript\./)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Audio hinzufügen' }));
    expect(onViewTranscription).toHaveBeenCalledTimes(1);
  });

  it('starts with the summary: the template, the example summary offered but not yet made, and no download', async () => {
    renderView(apiWithoutSampleSummary());
    expect(await screen.findByText('Vorschau · Zusammenfassung (Beispiel)')).toBeInTheDocument();
    expect(await screen.findByText('Noch keine Zusammenfassung')).toBeInTheDocument();
    expect(screen.getByText(/^Mit dem Beispieltranskript nach deiner Vorlage „/)).toBeInTheDocument();
    const create = screen.getByRole('button', { name: 'Beispiel-Zusammenfassung erstellen' });
    expect(create).toBeDisabled();
    expect(create).toHaveAccessibleDescription('Die Beispiel-Zusammenfassung ist bald verfügbar.');
    expect(screen.getByText('Herunterladen ist möglich, sobald ein Transkript existiert')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Als DOCX herunterladen' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Kopieren' })).toBeDisabled();
    // Nothing of the user's to write again: the preview's ↻ is off.
    expect(screen.getByRole('button', { name: 'Vorschau aktualisieren' })).toBeDisabled();
  });

  // ORACLE: the Atlas proposal after „Beispiel-Zusammenfassung erstellen": a notice with a spinner
  // („Zusammenfassung wird erstellt", „Je nach Länge …") over the template's sections in grey lines, then
  // „Beispiel · wird nicht gespeichert" over the summary, „Neu generieren" below it, the download still off.
  it('writes the example summary: the wait with the sections to come, then the summary said to be an example', async () => {
    renderView();
    await userEvent.click(await screen.findByRole('button', { name: 'Beispiel-Zusammenfassung erstellen' }));
    expect(await screen.findByText('Zusammenfassung wird erstellt')).toBeInTheDocument();
    expect(screen.getByText('Je nach Länge des Transkripts dauert das einen Moment.')).toBeInTheDocument();
    expect(screen.queryByText('Noch keine Zusammenfassung')).toBeNull();
    expect(await screen.findByText('Beispiel · wird nicht gespeichert')).toBeInTheDocument();
    expect(screen.getByText(/^Die Sitzung hat drei Punkte auf der Tagesordnung\./)).toBeInTheDocument();
    expect(screen.queryByText('Zusammenfassung wird erstellt')).toBeNull();
    expect(screen.getByRole('button', { name: 'Neu generieren' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Als DOCX herunterladen' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Kopieren' })).toBeDisabled();
  });

  it('writes the example again from the preview title without asking: nothing of the user’s is lost', async () => {
    renderView();
    await userEvent.click(await screen.findByRole('button', { name: 'Beispiel-Zusammenfassung erstellen' }));
    await screen.findByText('Beispiel · wird nicht gespeichert');
    await userEvent.click(screen.getByRole('button', { name: 'Zusammenfassung neu generieren' }));
    expect(showConfirm).not.toHaveBeenCalled();
    expect(await screen.findByText('Zusammenfassung wird erstellt')).toBeInTheDocument();
    expect(await screen.findByText('Beispiel · wird nicht gespeichert')).toBeInTheDocument();
  });

  // ORACLE: ki-chat / the Atlas proposal — the chevron beside the download shows the formats as a row of
  // buttons above it (DOCX, PDF, Markdown, TXT), the chosen one pressed, and hides them again.
  it('shows the formats as a row above the download from the chevron, and hides them again', async () => {
    renderView();
    const chevron = await screen.findByRole('button', { name: 'Format wählen' });
    expect(chevron).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('group', { name: 'Format wählen' })).toBeNull();
    await userEvent.click(chevron);
    expect(chevron).toHaveAttribute('aria-expanded', 'true');
    const formats = screen.getByRole('group', { name: 'Format wählen' });
    expect(chevron).toHaveAttribute('aria-controls', formats.id);
    expect(within(formats).getAllByRole('button').map((b) => b.textContent)).toEqual(['DOCX', 'PDF', 'Markdown', 'TXT']);
    expect(within(formats).getByRole('button', { name: 'DOCX' })).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(within(formats).getByRole('button', { name: 'PDF' }));
    expect(screen.getByRole('button', { name: 'Als PDF herunterladen' })).toBeDisabled();
    await userEvent.click(chevron);
    expect(screen.queryByRole('group', { name: 'Format wählen' })).toBeNull();
  });

  it('previews the other documents on the example transcript, still without a download', async () => {
    renderView();
    await userEvent.click(await screen.findByRole('button', { name: /Untertitel/ }));
    expect(screen.getByText('Vorschau · Untertitel (Beispiel)')).toBeInTheDocument();
    const preview = screen.getByLabelText('Vorschau', { selector: 'pre' });
    expect(within(preview).getByText(/Guten Morgen und herzlich willkommen zur Sitzung des Studienausschusses\./)).toBeInTheDocument();
    expect(preview).toHaveTextContent('00:00:00,000 --> 00:00:06,500');
    expect(screen.getByRole('button', { name: 'Als SRT herunterladen' })).toBeDisabled();
  });

  it('opens the export of the newest transcript instead, in place of this URL, once „Verlauf" has one', async () => {
    history.transcripts = [{ id: 'newest', name: 'Neu', updatedAt: '2026-12-14T10:00:00Z', pinned: false, unread: false }];
    renderView();
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('newest', 'export', { replace: true });
    expect(screen.queryByText('Beispielinhalt.')).toBeNull();
  });
});
