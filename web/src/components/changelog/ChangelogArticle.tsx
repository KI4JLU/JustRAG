import { Markdown, Separator } from '@ki4jlu/design-system';
import type { Language } from '../../i18n/translations';
import { changelogAnchor, type ChangelogEntry } from '../../changelog/entries';
import { formatReleaseDate } from '../../changelog/dates';

/**
 * One release as the changelog shows it — date and version, the headline,
 * the text — on the public page and in the release notes dialog alike.
 * `anchored` gives it the page's `#vYY-M-N` id; `separated` puts a rule above
 * it (between releases of one month).
 */
export function ChangelogArticle({ entry, language, separated = false, anchored = false }: {
  entry: ChangelogEntry;
  language: Language;
  separated?: boolean;
  anchored?: boolean;
}) {
  const id = changelogAnchor(entry.version);
  return (
    <>
      {separated && <Separator />}
      <article
        id={anchored ? id : undefined}
        aria-labelledby={`${id}-title`}
        className="flex scroll-mt-gutter flex-col gap-stack-sm"
      >
        <p className="m-0 text-label-sm text-on-surface-variant">
          <time dateTime={entry.date}>{formatReleaseDate(entry.date, language)}</time>
          {' · '}
          {entry.version}
        </p>
        {/* Below the page title (headline-md, 20px on mobile): the entry is a level under it. */}
        <h3 id={`${id}-title`} className="m-0 text-body-base font-semibold text-on-surface md:text-headline-md-mobile">{entry.title[language]}</h3>
        <Markdown className="text-body-base text-on-surface-variant">{entry.body[language]}</Markdown>
      </article>
    </>
  );
}
