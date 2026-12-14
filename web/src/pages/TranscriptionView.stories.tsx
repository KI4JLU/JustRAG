import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, userEvent, waitFor, within } from 'storybook/test';
import { TranscriptionView } from './TranscriptionView';
import { AuthProvider } from '../contexts/AuthContext';
import { ModalProvider } from '../contexts/ModalContext';
import { AppNavProvider } from '../contexts/AppNavContext';
import { KbSearchProvider } from '../contexts/KbSearchContext';
import { useKbSearchState } from '../hooks/useKbSearchState';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi } from '../components/transcription/fakeApi';
import { ToastStack } from '../components/ui/ToastStack';
import type { Job } from '../components/transcription/types';
import type { User } from '../types';

/* ---------------------------------------------------------------------------
 * „Transkription": the upload queue. The config is read through axios (mocked at the network
 * boundary, .storybook/mockApi.ts); the jobs go through an in-memory server
 * (components/transcription/fakeApi.ts), so the queue runs its whole way here: a file whose name
 * contains "kaputt" fails while it is transcribed, one with "zu-gross" is refused on upload. The
 * expected strings are the German ones of src/i18n/translations.transcription.ts.
 * ------------------------------------------------------------------------- */

const USER: User = { id: 'user-1', username: 'grace', role: 'user' };

const CONFIG = {
  enabled: true,
  limits: { maxFileBytes: 500 * 1024 * 1024, maxActiveJobs: 3, maxDurationSeconds: null },
};

const MB = 1024 * 1024;

function audio(name: string, size = 3 * MB): File {
  const file = new File([new Uint8Array(1)], name, { type: 'audio/mpeg', lastModified: 1 });
  Object.defineProperty(file, 'size', { value: size });
  return file;
}

const RESTORED: Job[] = [
  {
    id: 'job-1',
    filename: 'Vorlesung_03.mp3',
    size: 48 * MB,
    mimeType: 'audio/mpeg',
    duration: 3120,
    status: 'transcribing',
    progress: { percent: 55 },
    error: null,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:05:00Z',
    expiresAt: null,
  },
  {
    id: 'job-2',
    filename: 'Interview_Beck.m4a',
    size: 12 * MB,
    mimeType: 'audio/mp4',
    duration: 840,
    status: 'completed',
    progress: { percent: 100 },
    error: null,
    createdAt: '2026-12-01T09:00:00Z',
    updatedAt: '2026-12-01T09:20:00Z',
    expiresAt: null,
  },
];

function StoryKbSearchProvider({ children }: { children: React.ReactNode }) {
  const kbSearch = useKbSearchState();
  return <KbSearchProvider value={kbSearch}>{children}</KbSearchProvider>;
}

interface HarnessArgs {
  /** Jobs the user already has on the server. */
  jobs?: Job[];
  /** Milliseconds one step of an upload takes: slow enough to watch the bar. */
  stepMs?: number;
}

function Harness({ jobs, stepMs = 400 }: HarnessArgs) {
  // One server for the story's life: a new one per render would start the queue over.
  const [api] = useState(() => createFakeApi({ jobs, stepMs }));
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
            onViewTranscription: fn(),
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
            <TranscriptionView api={api} />
          </StoryKbSearchProvider>
        </AppNavProvider>
      </ModalProvider>
    </AuthProvider>
  );
}

const meta = {
  title: 'Views/TranscriptionView',
  component: Harness,
  parameters: { layout: 'fullscreen', api: { transcriptionConfig: CONFIG } },
  // The config is read once per session: each story starts without it.
  beforeEach: async () => {
    resetTranscriptionConfig();
    localStorage.setItem('language', 'de');
    return () => resetTranscriptionConfig();
  },
} satisfies Meta<typeof Harness>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The page at rest: the drop area, nothing in the queue yet. */
export const Default: Story = {
  play: async ({ canvas }) => {
    await expect(await canvas.findByRole('heading', { level: 1, name: 'Transkription' })).toBeInTheDocument();
    await expect(canvas.getByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder')).toBeInTheDocument();
    // ORACLE: the config's limit, 500 MB, in the hint.
    await expect(canvas.getByText(/Maximal 500\s?MB pro Datei/)).toBeInTheDocument();
    await expect(canvas.queryByRole('button', { name: 'Transkription starten' })).toBeNull();
  },
};

/** Files chosen: each is a ready row with its size, the settings of the next start appear. */
export const FilesChosen: Story = {
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder');
    const input = canvasElement.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [audio('Interview.mp3', 3 * MB), audio('Vorlesung.wav', 120 * MB)]);
    await expect(await canvas.findByText(/^Interview\.mp3/)).toBeInTheDocument();
    await expect(canvas.getByText(/^Vorlesung\.wav/)).toBeInTheDocument();
    await expect(canvas.getAllByText('Bereit für Transkription')).toHaveLength(2);
    // The list row's player (dense): the name and its size apart.
    await expect(canvas.getByText('Interview.mp3')).toBeInTheDocument();
    await expect(canvas.getByText('3.0 MB')).toBeInTheDocument();
    await expect(canvas.getByRole('button', { name: 'Transkription starten' })).toBeEnabled();
  },
};

/** A file the queue refuses is named in an error toast, as in „Mein Wissen“; the supported one is added. */
export const RefusedFiles: Story = {
  // The app mounts the toast container at its root; Storybook leaves it out (preview.tsx), so this story,
  // which shows the toast, brings its own.
  decorators: [
    (Story) => (
      <>
        <Story />
        <ToastStack />
      </>
    ),
  ],
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder');
    const input = canvasElement.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [audio('Interview.mp3'), new File(['x'], 'Notizen.txt', { type: 'text/plain' })], {
      applyAccept: false,
    });
    await expect(
      await within(document.body).findByText('Das Dateiformat von „Notizen.txt“ wird nicht unterstützt.'),
    ).toBeInTheDocument();
    await expect(canvas.getByText(/^Interview\.mp3/)).toBeInTheDocument();
  },
};

/** The start: the files go up with a bar each, then wait for the server. */
export const Uploading: Story = {
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder');
    const input = canvasElement.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [audio('Interview.mp3')]);
    await userEvent.click(await canvas.findByRole('button', { name: 'Transkription starten' }));
    await waitFor(() => expect(canvas.getByRole('progressbar', { name: 'Fortschritt von Interview.mp3' })).toBeInTheDocument());
    // While the file is worked on the button says so, as ki-chat, with a turning ring.
    await expect(canvas.getByRole('button', { name: 'Transkription läuft …' })).toBeDisabled();
  },
};

/** A file the server cannot transcribe, and one it refuses on upload: each shows why and can be tried again. */
export const Failed: Story = {
  args: { stepMs: 20 },
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder');
    const input = canvasElement.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [audio('zu-gross.mp3')]);
    await userEvent.click(await canvas.findByRole('button', { name: 'Transkription starten' }));
    // ORACLE: 413 `file_too_large` is the error mapper's „Datei zu groß".
    await expect(await canvas.findByText('Fehlgeschlagen')).toBeInTheDocument();
    await expect(canvas.getByRole('button', { name: 'Datei zu-gross.mp3 erneut versuchen' })).toBeInTheDocument();
  },
};

/** After a reload the jobs the server still has for the user are back, without their files. */
export const RestoredJobs: Story = {
  args: { jobs: RESTORED },
  play: async ({ canvas }) => {
    await expect(await canvas.findByText('Vorlesung_03.mp3')).toBeInTheDocument();
    await expect(canvas.getByText('Wird transkribiert')).toBeInTheDocument();
    await expect(canvas.getByText('Interview_Beck.m4a')).toBeInTheDocument();
    await expect(canvas.getByText('Transcription abgeschlossen')).toBeInTheDocument();
    // Nothing to try again: the bytes are not in this browser.
    await expect(canvas.queryByRole('button', { name: /erneut versuchen/ })).toBeNull();
  },
};

/** Switched off by the administrator. */
export const Disabled: Story = {
  parameters: { api: { transcriptionConfig: { ...CONFIG, enabled: false } } },
  play: async ({ canvas }) => {
    await expect(await canvas.findByText('Die Transkription ist für dich nicht freigeschaltet.')).toBeInTheDocument();
  },
};

/** More than one transcript: files go to the last one (or to the one whose „+“ opened the chooser), a transcript can be taken out. */
export const Transcripts: Story = {
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByText('Noch keine Audiodateien. Nimm oben etwas auf oder zieh eine Datei hierher, oder');
    const input = canvasElement.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [audio('Interview.mp3')]);
    await userEvent.click(await canvas.findByRole('button', { name: 'Neues Transkript hinzufügen' }));
    const second = await canvas.findByRole('region', { name: 'Transkript 2' });
    await expect(within(second).getByText(/Noch keine Dateien/)).toBeInTheDocument();

    // Without a „+“ the last transcript takes the file.
    await userEvent.upload(input, [audio('Vorlesung.wav')]);
    await expect(await within(second).findByText(/^Vorlesung\.wav/)).toBeInTheDocument();
    await expect(within(canvas.getByRole('region', { name: 'Transkript 1' })).getByText(/^Interview\.mp3/)).toBeInTheDocument();

    // A transcript without a job on the server goes at once, with its files.
    await userEvent.click(canvas.getByRole('button', { name: 'Transkript 2 löschen' }));
    await waitFor(() => expect(canvas.queryByRole('region', { name: 'Transkript 2' })).toBeNull());
  },
};
