import { useEffect, useRef } from 'react';
import { ExternalLink } from 'lucide-react';
import { useRouter } from '@tanstack/react-router';
import {
  Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogEyebrow, DialogFooter, DialogHeader, DialogPager, DialogTitle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { CHANGELOG_ENTRIES, changelogAnchor, type ChangelogEntry } from '../../changelog/entries';
import { useAuth } from '../../contexts/AuthContext';
import { appNameFrom, appNameText } from '../../utils/appName';
import { ChangelogArticle } from './ChangelogArticle';
import { clearReleaseNotes, showReleaseNotes, useReleaseNotesRequest } from '../../changelog/releaseNotesRequest';
import { PUBLIC_PATHS } from '../../routing/legal';

/** Shows the release notes dialog while a release is requested, wherever the user is in the app. */
export function ReleaseNotesHost() {
  const version = useReleaseNotesRequest();
  // The host lives as long as the signed-in session: a request must not
  // carry over to the next one.
  useEffect(() => clearReleaseNotes, []);
  if (!version || !CHANGELOG_ENTRIES.some((e) => e.version === version)) return null;
  // No key per release: paging stays in the one open dialog.
  return <ReleaseNotesDialog version={version} onShow={showReleaseNotes} onClose={clearReleaseNotes} />;
}

/**
 * One release's notes in a dialog, opened from its notification. The header
 * pages to the previous (older) and next (newer) release; the whole changelog
 * is the public page, which opens in a new tab like the legal pages, at the
 * release shown.
 */
export function ReleaseNotesDialog({ version, entries = CHANGELOG_ENTRIES, onShow, onClose }: {
  version: string;
  /** All releases, newest first. Defaults to the shipped notes; tests pass their own. */
  entries?: readonly ChangelogEntry[];
  onShow: (version: string) => void;
  onClose: () => void;
}) {
  const { t, language } = useTheme();
  const { siteConfigs } = useAuth();
  const appName = appNameText(appNameFrom(siteConfigs));
  const router = useRouter();
  const bodyRef = useRef<HTMLDivElement>(null);
  const index = Math.max(0, entries.findIndex((e) => e.version === version));
  const entry = entries[index];
  const older = entries[index + 1];
  const newer = index > 0 ? entries[index - 1] : undefined;
  const changelogHref = router.buildLocation({
    to: PUBLIC_PATHS.changelog,
    hash: changelogAnchor(entry.version),
  }).href;

  // Another release starts at its top, not where the last one was scrolled to.
  useEffect(() => { bodyRef.current?.scrollTo?.({ top: 0 }); }, [entry.version]);

  const position = t('changelogPosition')
    .replace('{n}', String(entries.length - index))
    .replace('{total}', String(entries.length));

  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
      <DialogContent closeLabel={t('close')} size="reading" scrollable="body">
        {/* Title, pager and the close button on one line (DialogEyebrow); the reading size sets the title's type and the room around the text. */}
        <DialogHeader className="text-left">
          <DialogEyebrow>
            <DialogTitle>{t('changelogTitle')}</DialogTitle>
            <DialogPager
              position={position}
              previousLabel={t('changelogOlder')}
              nextLabel={t('changelogNewer')}
              onPrevious={older ? () => onShow(older.version) : undefined}
              onNext={newer ? () => onShow(newer.version) : undefined}
            />
          </DialogEyebrow>
          <DialogDescription>{t('changelogDescription').replace('{name}', appName)}</DialogDescription>
        </DialogHeader>
        <DialogBody ref={bodyRef}>
          <ChangelogArticle entry={entry} language={language} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t('close')}</Button>
          <Button asChild>
            <a href={changelogHref} target="_blank" rel="noopener noreferrer" onClick={onClose}>
              {t('changelogSeeAll')}
              <ExternalLink size={16} aria-hidden="true" />
            </a>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
