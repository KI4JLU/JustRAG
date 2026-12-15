import { describe, it, expect, beforeEach, vi } from 'vitest';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { stubViewport } from '../../test/viewport';
import { RouterHarness } from '../../test/router';
import { translations, type Language } from '../../i18n/translations';
import { CHANGELOG_ENTRIES } from '../../changelog/entries';
import { clearReleaseNotes, showReleaseNotes } from '../../changelog/releaseNotesRequest';
import { useState } from 'react';
import { ReleaseNotesDialog } from './ReleaseNotesDialog';
import { ReleaseNotesHost } from './ReleaseNotesHost';
import type { ChangelogEntry } from '../../changelog/entries';

/* Oracle: the shipped notes (CHANGELOG_ENTRIES) and translations.ts. */

const themeMock = {
  language: 'en' as Language,
  t: (key: string) => translations[key as keyof typeof translations]?.en ?? key,
};
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ siteConfigs: { institution_name: 'JLU', system_name: 'Atlas' } }) }));

const entry = CHANGELOG_ENTRIES[0];

function renderHost() {
  return render(
    <RouterHarness path="/">
      <ReleaseNotesHost />
    </RouterHarness>,
  );
}

beforeEach(() => {
  stubViewport();
  clearReleaseNotes();
});

describe('ReleaseNotesHost', () => {
  it('shows nothing until a release is requested', async () => {
    renderHost();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it("opens a release's notes with a link to the whole changelog at that release", async () => {
    renderHost();
    act(() => showReleaseNotes(entry.version));
    const dialog = await screen.findByRole('dialog', { name: translations.changelogTitle.en });
    expect(within(dialog).getByRole('heading', { level: 3, name: entry.title.en })).toBeTruthy();
    expect(within(dialog).getByText(entry.version, { exact: false })).toBeTruthy();
    const link = within(dialog).getByRole('link', { name: translations.changelogSeeAll.en });
    expect(link.getAttribute('href')).toBe(`/changelog#${entry.version.replace(/\./g, '-')}`);
    expect(link.getAttribute('target')).toBe('_blank');
  });

  it('closes with the close button', async () => {
    renderHost();
    act(() => showReleaseNotes(entry.version));
    const dialog = await screen.findByRole('dialog');
    const closeButtons = within(dialog).getAllByRole('button', { name: translations.close.en });
    await userEvent.click(closeButtons[closeButtons.length - 1]);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('ignores a release without notes', async () => {
    renderHost();
    act(() => showReleaseNotes('v1.0.0'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

const fake = (version: string, date: string, title: string): ChangelogEntry => ({
  version, date, title: { de: title, en: title }, body: { de: `Body ${title}`, en: `Body ${title}` },
});
const ENTRIES = [
  fake('v26.12.1', '2026-12-11', 'Newest'),
  fake('v26.12.0', '2026-12-01', 'Middle'),
  fake('v26.11.0', '2026-11-06', 'Oldest'),
];

function Paging({ start }: { start: string }) {
  const [version, setVersion] = useState(start);
  return <ReleaseNotesDialog version={version} entries={ENTRIES} onShow={setVersion} onClose={() => {}} />;
}

describe('ReleaseNotesDialog paging', () => {
  it('pages to the previous (older) and next (newer) release and disables the ends', async () => {
    render(<RouterHarness path="/"><Paging start="v26.12.1" /></RouterHarness>);
    const user = userEvent.setup();
    const prev = () => screen.getByRole('button', { name: translations.changelogOlder.en });
    const next = () => screen.getByRole('button', { name: translations.changelogNewer.en });

    await screen.findByRole('heading', { level: 3, name: 'Newest' });
    expect(screen.getByText('3 of 3')).toBeTruthy();
    expect(next().hasAttribute('disabled')).toBe(true);

    await user.click(prev());
    await screen.findByRole('heading', { level: 3, name: 'Middle' });
    expect(screen.getByText('2 of 3')).toBeTruthy();
    expect(screen.getByRole('link', { name: translations.changelogSeeAll.en }).getAttribute('href')).toBe('/changelog#v26-12-0');

    await user.click(prev());
    await screen.findByRole('heading', { level: 3, name: 'Oldest' });
    expect(prev().hasAttribute('disabled')).toBe(true);

    await user.click(next());
    await screen.findByRole('heading', { level: 3, name: 'Middle' });
  });
});
