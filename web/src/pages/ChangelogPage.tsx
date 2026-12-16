import { useEffect, useMemo, type MouseEvent } from 'react';
import {
  Container, FilterChips, PageHeader, PageToolbar, Pagination, PaginationContent, PaginationEllipsis, PaginationItem, PaginationLink,
} from '@ki4jlu/design-system';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { useRouter, useRouterState } from '@tanstack/react-router';
import { useTheme } from '../contexts/ThemeContext';
import type { Language } from '../i18n/translations';
import { appNameFrom, appNameText } from '../utils/appName';
import { AppLogo } from '../components/shell/AppLogo';
import { useAppNavigate } from '../routing/navigation';
import { isPlainClick, PUBLIC_PATHS } from '../routing/legal';
import { CHANGELOG_ENTRIES, changelogAnchor, type ChangelogEntry } from '../changelog/entries';
import { ChangelogArticle } from '../components/changelog/ChangelogArticle';
import { formatReleaseMonth } from '../changelog/dates';
import { CHANGELOG_PAGE_SIZE, pageList } from '../changelog/paging';

interface ChangelogPageProps {
  siteConfigs?: Record<string, string> | null;
  /** The releases to show, newest first. Defaults to the shipped list; stories and tests pass their own. */
  entries?: readonly ChangelogEntry[];
}

interface Month {
  /** `YYYY-MM`. */
  key: string;
  label: string;
  entries: ChangelogEntry[];
}

const ALL = 'all';

/** `?page=` as a whole number, or NaN: the router hands back any JSON value. */
function pageNumber(value: unknown): number {
  if (typeof value === 'number') return value;
  if (typeof value === 'string' && /^\d+$/.test(value)) return Number(value);
  return Number.NaN;
}

/** The releases grouped by month, in the order given (newest first). */
function byMonth(entries: readonly ChangelogEntry[], language: Language): Month[] {
  const months: Month[] = [];
  for (const entry of entries) {
    const key = entry.date.slice(0, 7);
    let month = months.at(-1);
    if (month?.key !== key) {
      month = {
        key,
        label: formatReleaseMonth(entry.date, language),
        entries: [],
      };
      months.push(month);
    }
    month.entries.push(entry);
  }
  return months;
}

/**
 * „Neuigkeiten": what each release brought, newest first, grouped by month —
 * a public page like the legal pages (AppRoot renders it signed in or out).
 * The month chips filter the list (`?month=2026-11`), ten releases a page (`?page=2`);
 * `#v26-12-1` scrolls to that release, on its page when the link names none —
 * where the release notification leads.
 */
export function ChangelogPage({ siteConfigs, entries = CHANGELOG_ENTRIES }: ChangelogPageProps) {
  const appName = appNameText(appNameFrom(siteConfigs));
  const { t, language } = useTheme();
  const navigateTo = useAppNavigate();
  const router = useRouter();
  const homeHref = router.buildLocation({ to: '/' }).href;
  const hash = useRouterState({ select: (s) => s.location.hash });
  const pageParam = useRouterState({ select: (s) => pageNumber((s.location.search as { page?: unknown }).page) });
  const monthParam = useRouterState({ select: (s) => (s.location.search as { month?: unknown }).month });

  const months = useMemo(() => byMonth(entries, language), [entries, language]);
  // The month lives in the URL (`?month=2026-11`) so a page of it survives a
  // reload, a shared link and back; an unknown month shows all.
  const filter = typeof monthParam === 'string' && months.some((m) => m.key === monthParam) ? monthParam : ALL;
  const filtered = useMemo(
    () => (filter === ALL ? entries : entries.filter((e) => e.date.startsWith(filter))),
    [entries, filter],
  );
  const pageCount = Math.max(1, Math.ceil(filtered.length / CHANGELOG_PAGE_SIZE));
  // A link to one release without a page (the notification's) opens the page that holds it.
  const hashed = hash ? filtered.findIndex((e) => changelogAnchor(e.version) === hash) : -1;
  const requested = Number.isInteger(pageParam) && pageParam >= 1
    ? pageParam
    : hashed >= 0 ? Math.floor(hashed / CHANGELOG_PAGE_SIZE) + 1 : 1;
  const page = Math.min(requested, pageCount);
  const shown = useMemo(
    () => byMonth(filtered.slice((page - 1) * CHANGELOG_PAGE_SIZE, page * CHANGELOG_PAGE_SIZE), language),
    [filtered, page, language],
  );

  const searchFor = (month: string, n: number) => ({
    ...(month === ALL ? {} : { month }),
    ...(n > 1 ? { page: n } : {}),
  });
  const pageHref = (n: number) =>
    router.buildLocation({ to: PUBLIC_PATHS.changelog, search: searchFor(filter, n) } as never).href;
  const goToPage = (n: number) => (e: MouseEvent<HTMLAnchorElement>) => {
    if (!isPlainClick(e)) return;
    e.preventDefault();
    void router.navigate({ to: PUBLIC_PATHS.changelog, search: searchFor(filter, n) } as never);
    window.scrollTo?.({ top: 0 });
  };
  // Another month starts on its first page.
  const changeFilter = (value: string) => {
    void router.navigate({ to: PUBLIC_PATHS.changelog, search: searchFor(value, 1) } as never);
  };
  const options = useMemo(() => [
    { value: ALL, label: t('changelogAll'), count: entries.length },
    ...months.map((m) => ({ value: m.key, label: m.label, count: m.entries.length })),
  ], [months, entries.length, t]);

  // A link to one release (the notification's) brings it into view. The page
  // opens on every month and its list needs no data, so it is there by now.
  useEffect(() => {
    if (hash) document.getElementById(hash)?.scrollIntoView({ block: 'start' });
  }, [hash, page]);

  return (
    <main className="min-h-dvh bg-surface text-on-surface">
      <Container size="reading" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
        <PageHeader
          title={t('changelogTitle')}
          description={t('changelogDescription').replace('{name}', appName)}
          home={{
            logo: <AppLogo siteConfigs={siteConfigs} size="xl" />,
            label: t('goToApp').replace('{name}', appName),
            href: homeHref,
            onClick: (e: MouseEvent<HTMLAnchorElement>) => {
              if (!isPlainClick(e)) return;
              e.preventDefault();
              navigateTo({ view: 'my-topics' });
            },
          }}
        />
        {entries.length > 0 && (
          <PageToolbar
            filters={(
              <FilterChips
                aria-label={t('changelogFilterLabel')}
                options={options}
                value={filter}
                onValueChange={changeFilter}
              />
            )}
          />
        )}

        {entries.length === 0 ? (
          <p className="m-0 text-body-base text-on-surface-variant">{t('changelogEmpty')}</p>
        ) : shown.map((month) => (
          <section key={month.key} aria-labelledby={`month-${month.key}`} className="flex flex-col gap-stack-lg">
            <h2 id={`month-${month.key}`} className="m-0 text-label-sm text-on-surface-variant">{month.label}</h2>
            {month.entries.map((entry, i) => (
              <ChangelogArticle key={entry.version} entry={entry} language={language} separated={i > 0} anchored />
            ))}
          </section>
        ))}

        {pageCount > 1 && (
          <Pagination aria-label={t('changelogPages')}>
            <PaginationContent>
              {page > 1 && (
                <PaginationItem>
                  <PaginationLink href={pageHref(page - 1)} onClick={goToPage(page - 1)} aria-label={t('changelogPagePrevious')}>
                    <ChevronLeft aria-hidden="true" />
                  </PaginationLink>
                </PaginationItem>
              )}
              {pageList(page, pageCount).map((n, i) => (
                <PaginationItem key={n ?? `gap-${i}`}>
                  {n === null ? <PaginationEllipsis /> : (
                    <PaginationLink href={pageHref(n)} onClick={goToPage(n)} isActive={n === page} aria-label={t('changelogPageN').replace('{n}', String(n))}>
                      {n}
                    </PaginationLink>
                  )}
                </PaginationItem>
              ))}
              {page < pageCount && (
                <PaginationItem>
                  <PaginationLink href={pageHref(page + 1)} onClick={goToPage(page + 1)} aria-label={t('changelogPageNext')}>
                    <ChevronRight aria-hidden="true" />
                  </PaginationLink>
                </PaginationItem>
              )}
            </PaginationContent>
          </Pagination>
        )}
      </Container>
    </main>
  );
}
