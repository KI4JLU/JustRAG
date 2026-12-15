import { lazy, Suspense, useEffect } from 'react';
import { changelogHead } from '../../changelog/heads';
import { clearReleaseNotes, showReleaseNotes, useReleaseNotesRequest } from '../../changelog/releaseNotesRequest';

// Loaded on the first request: it brings every release's text with it.
const ReleaseNotesDialog = lazy(() => import('./ReleaseNotesDialog').then((m) => ({ default: m.ReleaseNotesDialog })));

/** Shows the release notes dialog while a release is requested, wherever the user is in the app. */
export function ReleaseNotesHost() {
  const version = useReleaseNotesRequest();
  // The host lives as long as the signed-in session: a request must not
  // carry over to the next one.
  useEffect(() => clearReleaseNotes, []);
  if (!version || !changelogHead(version)) return null;
  // No key per release: paging stays in the one open dialog.
  return (
    <Suspense fallback={null}>
      <ReleaseNotesDialog version={version} onShow={showReleaseNotes} onClose={clearReleaseNotes} />
    </Suspense>
  );
}
