import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, userEvent, waitFor, within } from 'storybook/test';
import { TranscriptionResultView } from './TranscriptionResultView';
import { AuthProvider } from '../contexts/AuthContext';
import { ModalProvider } from '../contexts/ModalContext';
import { AppNavProvider } from '../contexts/AppNavContext';
import { KbSearchProvider } from '../contexts/KbSearchContext';
import { useKbSearchState } from '../hooks/useKbSearchState';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi } from '../components/transcription/fakeApi';
import type { Job, TranscriptionApi } from '../components/transcription/types';
import type { User } from '../types';

/* ---------------------------------------------------------------------------
 * „Transkription", one result: the text as speaker blocks beside the waveform whose bars are coloured
 * by who speaks. The config goes through axios (mocked at the network boundary,
 * .storybook/mockApi.ts); the job, its result and its audio (a synthesised tone) come from the
 * in-memory server (components/transcription/fakeApi.ts). The expected strings are the German ones
 * of src/i18n/translations.transcription.ts.
 * ------------------------------------------------------------------------- */

const USER: User = { id: 'user-1', username: 'grace', role: 'user' };

const CONFIG = {
  enabled: true,
  limits: { maxFileBytes: 500 * 1024 * 1024, maxActiveJobs: 3, maxDurationSeconds: null },
};

const COMPLETED: Job = {
  id: 'job-1',
  filename: 'Sitzung_Fachbereichsrat.mp3',
  size: 48 * 1024 * 1024,
  mimeType: 'audio/mpeg',
  duration: 94,
  status: 'completed',
  progress: { percent: 100 },
  error: null,
  createdAt: '2026-12-01T10:00:00Z',
  updatedAt: '2026-12-01T10:05:00Z',
  expiresAt: null,
};

function StoryKbSearchProvider({ children }: { children: React.ReactNode }) {
  const kbSearch = useKbSearchState();
  return <KbSearchProvider value={kbSearch}>{children}</KbSearchProvider>;
}

type Mode = 'default' | 'group' | 'audioFailed' | 'notReady' | 'notFound';

/** A transcript of two recordings („Transkript 1"): the same session in two parts. */
const GROUP = { groupId: 'group-1', groupName: 'Transkript 1' };
const PARTS: Job[] = [
  { ...COMPLETED, ...GROUP, filename: 'Sitzung_Teil_1.mp3', groupOrder: 0 },
  { ...COMPLETED, ...GROUP, id: 'job-2', filename: 'Sitzung_Teil_2.mp3', groupOrder: 1 },
];

interface HarnessArgs {
  mode?: Mode;
  onBack?: () => void;
}

function Harness({ mode = 'default', onBack }: HarnessArgs) {
  // A view tab navigates; here it switches the view in place, as the router would by the URL.
  const [tab, setTab] = useState<'preview' | 'export'>('preview');
  const [api] = useState<TranscriptionApi>(() => {
    const running: Job = { ...COMPLETED, status: 'transcribing', progress: { percent: 30 } };
    const fake = createFakeApi({ jobs: mode === 'group' ? PARTS : [mode === 'notReady' ? running : COMPLETED] });
    return mode === 'audioFailed' ? { ...fake, fetchAudio: () => Promise.reject(new Error('down')) } : fake;
  });
  return (
    <AuthProvider user={USER} token="story-token" logout={fn()} siteConfigs={{}}>
      <ModalProvider>
        <AppNavProvider
          value={{
            onViewMyTopics: fn(),
            onViewSharedTopics: fn(),
            onViewDiscover: fn(),
            onViewTranslator: fn(),
            onViewFiles: fn(),
            onViewTranscription: onBack ?? fn(),
            onOpenTranscriptionResult: (_id, next) => setTab(next === 'export' ? 'export' : 'preview'),
            onViewProfile: fn(),
            onViewLegal: fn(),
            onOpenTopic: fn(),
            onOpenSource: fn(),
            onOpenChat: fn(),
            onOpenTopicSettings: fn(),
            onOpenRagSettings: fn(),
          }}
        >
          <StoryKbSearchProvider>
            <TranscriptionResultView
              transcriptId={mode === 'notFound' ? 'unknown-job' : mode === 'group' ? GROUP.groupId : COMPLETED.id}
              api={api}
              tab={tab}
            />
          </StoryKbSearchProvider>
        </AppNavProvider>
      </ModalProvider>
    </AuthProvider>
  );
}

const meta = {
  title: 'Views/TranscriptionResultView',
  component: Harness,
  parameters: { layout: 'fullscreen', api: { transcriptionConfig: CONFIG } },
  // The config is read once per session: each story starts without it.
  beforeEach: async () => {
    resetTranscriptionConfig();
    localStorage.setItem('language', 'de');
    // The chosen summary template is remembered in the browser: each story starts without one.
    localStorage.removeItem('transcriptionTemplate');
    return () => resetTranscriptionConfig();
  },
  args: { onBack: fn() },
} satisfies Meta<typeof Harness>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The result: the player over the coloured speakers, the text as blocks, one per turn. */
export const Default: Story = {
  play: async ({ canvas }) => {
    const list = await canvas.findByRole('list', { name: 'Transkript' });
    // ORACLE: six blocks, written out from components/transcription/fakeResult.ts.
    const blocks = within(list).getAllByRole('listitem');
    await expect(blocks).toHaveLength(6);
    await expect(within(blocks[0]!).getByText('Frau Becker')).toBeInTheDocument();
    await expect(within(blocks[3]!).getByText('Unbekannt 1')).toBeInTheDocument();
    await expect(within(blocks[3]!).getByText('[00:00:48]')).toBeInTheDocument();
    await expect(
      await canvas.findByRole('slider', { name: 'Position in Sitzung_Fachbereichsrat' }),
    ).toBeInTheDocument();
  },
};

/**
 * A transcript of two files, as ki-chat's „Transcript 1": one title, the text of both after each other with the
 * second file's times from the start of the first, one player over both.
 */
export const GroupOfFiles: Story = {
  args: { mode: 'group' },
  play: async ({ canvas }) => {
    const list = await canvas.findByRole('list', { name: 'Transkript' });
    // ORACLE: six blocks per file (fakeResult.ts); Frau Becker ends the first and starts the second: 11.
    const blocks = within(list).getAllByRole('listitem');
    await expect(blocks).toHaveLength(11);
    // Herr Aydin 15 s into the second file, which starts after the first's 94 s.
    await expect(within(blocks[6]!).getByText('[00:01:49]')).toBeInTheDocument();
    const slider = await canvas.findByRole('slider', { name: 'Position in Transkript 1' });
    await waitFor(() => expect(slider).toHaveAttribute('aria-valuemax', '188'));
  },
};

/** A block's time jumps the player there, and the block the player is in is marked. */
export const SeeksToABlock: Story = {
  play: async ({ canvas }) => {
    const list = await canvas.findByRole('list', { name: 'Transkript' });
    const block = within(list).getAllByRole('listitem')[1]!;
    // The audio is there once its length is known.
    const slider = await canvas.findByRole('slider', { name: 'Position in Sitzung_Fachbereichsrat' });
    await waitFor(() => expect(slider).toHaveAttribute('aria-valuemax', '94'));
    await userEvent.click(within(block).getByRole('button', { name: 'Zu 00:00:15 springen' }));
    // ORACLE: the second block starts at 15 s (components/transcription/fakeResult.ts).
    await waitFor(() => expect(slider).toHaveAttribute('aria-valuenow', '15'));
    await waitFor(() => expect(block).toHaveAttribute('aria-current', 'true'));
  },
};

/** The audio did not load: the text is there, and says so. */
export const AudioFailed: Story = {
  args: { mode: 'audioFailed' },
  play: async ({ canvas }) => {
    await expect(
      await canvas.findByText('Das Audio konnte nicht geladen werden. Der Text ist trotzdem verfügbar.'),
    ).toBeInTheDocument();
    const list = await canvas.findByRole('list', { name: 'Transkript' });
    await expect(within(list).getAllByRole('listitem')).toHaveLength(6);
  },
};

/** The job is still running. */
export const NotReady: Story = {
  args: { mode: 'notReady' },
  play: async ({ canvas }) => {
    await expect(await canvas.findByText('Diese Transkription ist noch nicht fertig.')).toBeInTheDocument();
  },
};

/** An expired, deleted or foreign job. */
export const NotFound: Story = {
  args: { mode: 'notFound' },
  play: async ({ canvas }) => {
    await expect(await canvas.findByText(/Diese Transkription wurde nicht gefunden/)).toBeInTheDocument();
  },
};

/** Chooses a format in the row the chevron beside the download shows, opening the row when it is shut. */
async function chooseFormat(canvas: ReturnType<typeof within>, name: string): Promise<void> {
  const chevron = canvas.getByRole('button', { name: 'Format wählen' });
  if (chevron.getAttribute('aria-expanded') !== 'true') await userEvent.click(chevron);
  await userEvent.click(within(canvas.getByRole('group', { name: 'Format wählen' })).getByRole('button', { name }));
}

/** The Export tab: what to export, its preview, the download; the format is chosen beside the button. */
export const ExportTab: Story = {
  play: async ({ canvas }) => {
    await canvas.findByRole('list', { name: 'Transkript' });
    await userEvent.click(canvas.getByRole('tab', { name: 'Export' }));
    // The summary starts the tab; the full text next, as Word: a card per statement, its formatting named above.
    await userEvent.click(canvas.getByRole('button', { name: /Volltext-Transkript/ }));
    await expect(canvas.getByRole('button', { name: /Dialog \(Standard\)/ })).toBeInTheDocument();
    const statements = within(canvas.getByRole('list', { name: 'Volltext-Transkript' })).getAllByRole('listitem');
    await expect(statements[0]).toHaveTextContent(/Frau Becker\s*\[00:00:00\]\s*Guten Morgen/);
    await expect(canvas.getByRole('button', { name: 'Als DOCX herunterladen' })).toBeEnabled();

    // PDF from the row of formats the chevron beside the button shows.
    await chooseFormat(canvas, 'PDF');
    await expect(await canvas.findByRole('button', { name: 'Als PDF herunterladen' })).toBeInTheDocument();

    await userEvent.click(canvas.getByRole('button', { name: /Untertitel/ }));
    const preview = await canvas.findByLabelText('Vorschau', { selector: 'pre' });
    await waitFor(() => expect(preview.textContent).toMatch(/^1\n00:00:00,000 --> 00:00:07,500/));
    await expect(canvas.getByRole('button', { name: 'Als SRT herunterladen' })).toBeInTheDocument();

    // WebVTT from the same row.
    await chooseFormat(canvas, 'WebVTT');
    await waitFor(() => expect(preview.textContent).toMatch(/^WEBVTT\n\n00:00:00\.000 --> 00:00:07\.500/));
    await expect(canvas.getByRole('button', { name: 'Als WebVTT herunterladen' })).toBeInTheDocument();

  },
};

/** The summary: a template, what it will write, then the summary formatted, to download and copy. */
export const Summary: Story = {
  play: async ({ canvas }) => {
    await canvas.findByRole('list', { name: 'Transkript' });
    await userEvent.click(canvas.getByRole('tab', { name: 'Export' }));
    await expect(await canvas.findByText('Noch keine Zusammenfassung')).toBeInTheDocument();
    await expect(canvas.getByText('Zusammenfassung noch nicht erstellt')).toBeInTheDocument();
    await expect(canvas.getByRole('button', { name: 'Als DOCX herunterladen' })).toBeDisabled();

    // Another template: its sections are what will be written.
    await userEvent.click(await canvas.findByRole('button', { name: /Standard-Protokoll/ }));
    // „Ändern“ opens the templates in the place of the preview: the card of one and its „Verwenden“.
    await expect(await canvas.findByRole('heading', { name: 'Vorlage wählen' })).toBeInTheDocument();
    await userEvent.click(canvas.getByRole('button', { name: 'Vorlage Meeting-Protokoll verwenden' }));
    await expect(await canvas.findByText('Beschlüsse')).toBeInTheDocument();

    await userEvent.click(canvas.getByRole('button', { name: 'Zusammenfassung erstellen' }));
    // One bold word per section of the template (three sections).
    await expect(await canvas.findAllByText('Evaluation', { selector: 'strong' }, { timeout: 5000 })).toHaveLength(3);
    await expect(canvas.getByRole('button', { name: 'Als DOCX herunterladen' })).toBeEnabled();
  },
};

/** „Formatierung anpassen“ (the Atlas proposal, ki-chat): presets, switches, order, speakers, and the text as it then looks. */
export const Formatting: Story = {
  play: async ({ canvas }) => {
    await canvas.findByRole('list', { name: 'Transkript' });
    await userEvent.click(canvas.getByRole('tab', { name: 'Export' }));
    await userEvent.click(canvas.getByRole('button', { name: /Volltext-Transkript/ }));
    await userEvent.click(canvas.getByRole('button', { name: /Dialog \(Standard\)/ }));
    await expect(canvas.getByRole('heading', { name: 'Formatierung anpassen' })).toBeInTheDocument();
    // „Lesefassung“: names, no times — the preview beside it follows at once.
    await userEvent.click(canvas.getByRole('button', { name: /Lesefassung/ }));
    const statements = within(canvas.getByRole('list', { name: 'Volltext-Transkript' })).getAllByRole('listitem');
    await expect(statements[0]).toHaveTextContent('Frau Becker');
    await expect(statements[0]).not.toHaveTextContent('[00:00:00]');
  },
};
