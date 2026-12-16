import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionBreadcrumb } from './TranscriptionBreadcrumb';
import { refreshTranscriptionHistory, resetTranscriptionHistory } from './transcriptionHistory';
import { setRecordingSession } from './recordingSession';
import type { Job, TranscriptionApi } from './types';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));

// ORACLE: the topic's bar (AppChrome's pageLabel): „section / name", the section a real link that a plain click
// keeps in the app — here „Transkription / <transcript>".
const job = (id: string, filename: string, groupName?: string): Job => ({
  id, filename, groupId: groupName ? 'g1' : null, groupName: groupName ?? null, size: 1, mimeType: 'audio/mpeg', duration: 60, status: 'completed', progress: null, error: null,
  createdAt: '2026-12-08T10:00:00Z', updatedAt: '2026-12-08T10:00:00Z', expiresAt: null,
});

beforeEach(() => {
  resetTranscriptionHistory();
  setRecordingSession(null);
});

describe('TranscriptionBreadcrumb', () => {
  it('names the queue and the open transcript, and goes back to the queue on a plain click', async () => {
    await refreshTranscriptionHistory({
      listJobs: vi.fn(async () => [job('j1', 'huckfinn_01.mp3', 'Transkript 1'), job('j2', 'huckfinn_02.mp3', 'Transkript 1')]),
    } as unknown as TranscriptionApi);
    const onViewTranscription = vi.fn();
    render(<TranscriptionBreadcrumb transcriptId="g1" onViewTranscription={onViewTranscription} />);
    const link = screen.getByRole('link', { name: 'transcriptionTitle' });
    expect(link).toHaveAttribute('href', '/transcription');
    expect(screen.getByText('Transkript 1')).toHaveAttribute('aria-current', 'page');
    await userEvent.click(link);
    expect(onViewTranscription).toHaveBeenCalledTimes(1);
  });

  it('says only „Transkription" while the transcript is not known', async () => {
    await refreshTranscriptionHistory({ listJobs: vi.fn(async () => []) } as unknown as TranscriptionApi);
    render(<TranscriptionBreadcrumb transcriptId="gone" />);
    expect(screen.getByRole('link', { name: 'transcriptionTitle' })).toBeInTheDocument();
    expect(screen.queryByText('/')).toBeNull();
  });

  // ORACLE: the user's call (2026-12-15) — while the recording page records, the bar says
  // „Transkription / Neue Aufnahme", and „Transkription" stops the recording (kept as a file) first.
  it('says „Neue Aufnahme" while recording, and stops the recording before it goes back', async () => {
    const stop = vi.fn();
    setRecordingSession(stop);
    const onViewTranscription = vi.fn();
    render(<TranscriptionBreadcrumb transcriptId={null} onViewTranscription={onViewTranscription} />);
    expect(screen.getByText('transcriptionRecordNew')).toHaveAttribute('aria-current', 'page');
    await userEvent.click(screen.getByRole('link', { name: 'transcriptionTitle' }));
    expect(stop).toHaveBeenCalledTimes(1);
    expect(onViewTranscription).toHaveBeenCalledTimes(1);
    expect(stop.mock.invocationCallOrder[0]).toBeLessThan(onViewTranscription.mock.invocationCallOrder[0]);
  });

  it('leaves a recording alone on a click that opens a new tab', async () => {
    const stop = vi.fn();
    setRecordingSession(stop);
    render(<TranscriptionBreadcrumb transcriptId={null} onViewTranscription={vi.fn()} />);
    const user = userEvent.setup();
    await user.keyboard('{Control>}');
    await user.click(screen.getByRole('link', { name: 'transcriptionTitle' }));
    await user.keyboard('{/Control}');
    expect(stop).not.toHaveBeenCalled();
  });
});
