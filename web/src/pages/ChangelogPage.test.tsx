import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { stubViewport } from '../test/viewport';
import { RouterHarness } from '../test/router';
import { translations, type Language } from '../i18n/translations';
import { ChangelogPage } from './ChangelogPage';
import { pageList } from '../changelog/paging';
import type { ChangelogEntry } from '../changelog/entries';

/* Oracle: the entries passed in (their titles, dates, versions) and
 * translations.ts for the page's own strings. */

// One stable object: `t` feeds memoised options (see LegalPage.test.tsx).
const themeMock = {
  language: 'en' as Language,
  t: (key: string) => translations[key as keyof typeof translations]?.en ?? key,
};
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));

const entry = (version: string, date: string, title: string): ChangelogEntry => ({
  version, date, title: { de: title, en: title }, body: { de: `Body ${title}`, en: `Body ${title}` },
});

const ENTRIES = [
  entry('v26.12.1', '2026-12-11', 'Join topics'),
  entry('v26.12.0', '2026-12-01', 'Background answers'),
  entry('v26.11.0', '2026-11-06', 'Notifications'),
];

function renderPage(entries: readonly ChangelogEntry[] = ENTRIES, path = '/changelog') {
  return render(
    <RouterHarness path={path}>
      <ChangelogPage entries={entries} />
    </RouterHarness>,
  );
}

beforeEach(() => {
  stubViewport();
  Element.prototype.scrollIntoView = vi.fn();
});

describe('ChangelogPage', () => {
  it('has one <h1>, a month heading per month and an article per release, newest first', async () => {
    renderPage();
    expect(await screen.findByRole('heading', { level: 1, name: translations.changelogTitle.en })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['December 2026', 'November 2026']);
    expect(screen.getAllByRole('article').map((a) => within(a).getByRole('heading', { level: 3 }).textContent))
      .toEqual(['Join topics', 'Background answers', 'Notifications']);
  });

  it('gives each release an anchor from its version and shows its date', async () => {
    renderPage();
    const article = await screen.findByRole('article', { name: 'Join topics' });
    expect(article.id).toBe('v26-12-1');
    expect(within(article).getByText('11 December 2026').tagName).toBe('TIME');
    expect(within(article).getByText(/v26\.12\.1/)).toBeInTheDocument();
  });

  it('filters to one month with its chip, and back to all', async () => {
    renderPage();
    const chips = await screen.findByRole('group', { name: translations.changelogFilterLabel.en });
    await userEvent.click(within(chips).getByRole('button', { name: /November 2026/ }));
    expect(screen.getAllByRole('article')).toHaveLength(1);
    expect(screen.getByRole('article', { name: 'Notifications' })).toBeInTheDocument();
    await userEvent.click(within(chips).getByRole('button', { name: /All/ }));
    expect(screen.getAllByRole('article')).toHaveLength(3);
  });

  it('scrolls to the release a link names (#v26-12-0)', async () => {
    renderPage(ENTRIES, '/changelog#v26-12-0');
    const article = await screen.findByRole('article', { name: 'Background answers' });
    expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts).toContain(article);
  });

  it('says so when there are no releases yet, without month chips', async () => {
    renderPage([]);
    expect(await screen.findByText(translations.changelogEmpty.en)).toBeInTheDocument();
    expect(screen.queryByRole('group')).toBeNull();
  });

  it('shows the month chips with a single month too, between the header and the months', async () => {
    renderPage([ENTRIES[0]]);
    const chips = await screen.findByRole('group', { name: translations.changelogFilterLabel.en });
    const month = screen.getByRole('heading', { level: 2, name: 'December 2026' });
    // Document order: header, chips, month.
    expect(screen.getByRole('heading', { level: 1 }).compareDocumentPosition(chips) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(chips.compareDocumentPosition(month) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  describe('paging', () => {
    // 23 releases, newest first: v26.12.23 … v26.12.1, all in December.
    const MANY = Array.from({ length: 23 }, (_, i) => {
      const n = 23 - i;
      return entry(`v26.12.${n}`, `2026-12-${String(Math.min(n, 28)).padStart(2, '0')}`, `Release ${n}`);
    });

    it('shows ten releases a page with links to every page, the first current', async () => {
      renderPage(MANY);
      await screen.findByRole('article', { name: 'Release 23' });
      expect(screen.getAllByRole('article')).toHaveLength(10);
      const nav = screen.getByRole('navigation', { name: translations.changelogPages.en });
      expect(within(nav).getByRole('link', { name: 'Page 1' })).toHaveAttribute('aria-current', 'page');
      expect(within(nav).getByRole('link', { name: 'Page 3' })).toHaveAttribute('href', '/changelog?page=3');
      expect(within(nav).queryByRole('link', { name: translations.changelogPagePrevious.en })).toBeNull();
    });

    it('goes to the page a link names', async () => {
      renderPage(MANY);
      const nav = await screen.findByRole('navigation', { name: translations.changelogPages.en });
      await userEvent.click(within(nav).getByRole('link', { name: translations.changelogPageNext.en }));
      expect(await screen.findByRole('article', { name: 'Release 13' })).toBeInTheDocument();
      expect(screen.getAllByRole('article')).toHaveLength(10);
      expect(screen.queryByRole('article', { name: 'Release 23' })).toBeNull();
    });

    it('opens the last page with the rest', async () => {
      renderPage(MANY, '/changelog?page=3');
      expect(await screen.findByRole('article', { name: 'Release 3' })).toBeInTheDocument();
      expect(screen.getAllByRole('article')).toHaveLength(3);
    });

    it('opens the page that holds the release a link names without a page', async () => {
      renderPage(MANY, '/changelog#v26-12-5');
      const article = await screen.findByRole('article', { name: 'Release 5' });
      expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts).toContain(article);
      expect(screen.getByRole('link', { name: 'Page 2' })).toHaveAttribute('aria-current', 'page');
    });
    // 12 November releases under the 23 December ones.
    const NOVEMBER = Array.from({ length: 12 }, (_, i) => {
      const n = 12 - i;
      return entry(`v26.11.${n}`, `2026-11-${String(n).padStart(2, '0')}`, `November ${n}`);
    });

    it('keeps the month in the URL, so a page of one month survives a reload', async () => {
      renderPage([...MANY, ...NOVEMBER], '/changelog?month=2026-11&page=2');
      expect(await screen.findByRole('article', { name: 'November 2' })).toBeInTheDocument();
      expect(screen.getAllByRole('article')).toHaveLength(2);
      const nav = screen.getByRole('navigation', { name: translations.changelogPages.en });
      expect(within(nav).getByRole('link', { name: 'Page 1' })).toHaveAttribute('href', '/changelog?month=2026-11');
    });

    it('starts a month on its first page and puts it in the URL', async () => {
      renderPage([...MANY, ...NOVEMBER], '/changelog?page=2');
      const chips = await screen.findByRole('group', { name: translations.changelogFilterLabel.en });
      await userEvent.click(within(chips).getByRole('button', { name: /November 2026/ }));
      expect(await screen.findByRole('article', { name: 'November 12' })).toBeInTheDocument();
      expect(screen.getAllByRole('article')).toHaveLength(10);
      const nav = screen.getByRole('navigation', { name: translations.changelogPages.en });
      expect(within(nav).getByRole('link', { name: 'Page 2' })).toHaveAttribute('href', '/changelog?month=2026-11&page=2');
    });

    it('opens the first page for a page that is no number', async () => {
      renderPage(MANY, '/changelog?page=%7B%22toString%22%3Anull%7D');
      expect(await screen.findByRole('article', { name: 'Release 23' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'Page 1' })).toHaveAttribute('aria-current', 'page');
    });
  });

  it('lists every page up to seven, else the ends and the pages around the current one', () => {
    expect(pageList(1, 3)).toEqual([1, 2, 3]);
    expect(pageList(1, 10)).toEqual([1, 2, 3, 4, 5, null, 10]);
    expect(pageList(5, 10)).toEqual([1, null, 4, 5, 6, null, 10]);
    expect(pageList(10, 10)).toEqual([1, null, 6, 7, 8, 9, 10]);
  });
});
