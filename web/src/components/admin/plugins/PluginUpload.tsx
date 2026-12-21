import type { ReactNode } from 'react';
import { FileArchive } from 'lucide-react';
import { Alert, FileDropzone } from '@ki4jlu/design-system';
import type { usePluginZipUpload } from '../../../hooks/usePluginZipUpload';

/** The drop area for a plugin zip, with its picker and error. */
export function PluginZipDropzone({ zip, title, hint, showError = true }: {
    zip: ReturnType<typeof usePluginZipUpload>; title: ReactNode; hint: ReactNode;
    /** false when the page shows `zip.error` where every tab sees it. */
    showError?: boolean;
}) {
    return <>
        <FileDropzone icon={<FileArchive />} title={title} hint={hint} aria-busy={zip.busy || undefined}
            aria-disabled={zip.blocked || undefined} onBrowse={zip.browse} onFiles={files => void zip.upload(files[0])} />
        {zip.picker}
        {showError && zip.error && <Alert tone="error">{zip.error}</Alert>}
    </>;
}
