import { lazy, Suspense, useEffect } from 'react';
import { Loader2 } from 'lucide-react';
import { useKbCore } from '../../contexts/KbCoreContext';
import { useKbData } from '../../contexts/KbDataContext';
import { useKbSourceRights } from '../../hooks/useKbSourceRights';
import { singlePageOf, websiteSync } from '../sources/sourceDetails';

const TextSourceViewer = lazy(() => import('../sidebar/TextSourceModal').then(module => ({ default: module.TextSourceViewer })));
const PdfPreviewModal = lazy(() => import('../preview/PdfPreviewModal').then(module => ({ default: module.PdfPreviewModal })));
const MediaPreviewModal = lazy(() => import('../preview/MediaPreviewModal').then(module => ({ default: module.MediaPreviewModal })));
const TablePreviewDialog = lazy(() => import('../tablePreview/TablePreviewDialog').then(module => ({ default: module.TablePreviewDialog })));
const WebResultsEditor = lazy(() => import('../sources/WebResultsEditor').then(module => ({ default: module.WebResultsEditor })));

/** A website's new copy that cannot be read is asked for again, for a minute. */
const COPY_RETRY_MS = 5000;
const COPY_RETRIES = 12;

export function TopicModals() {
  const { currentKb } = useKbCore();
  const { fileMgmt, webTools, webSources, syncingWebSourceIds, syncWebSourceNow } = useKbData();
  // The previews read a KB file with previewSources; their download action
  // needs downloadSources of the file's own topic. A preview outlives a topic
  // switch, so the open topic's right counts only for a file in its list;
  // anything else (a stale preview, a list not loaded yet) offers no
  // download. A library file (a chat attachment) is the caller's own: always
  // downloadable.
  const { downloadSources, manageSources } = useKbSourceRights();
  const mayDownload = (fileId: string | undefined) =>
    downloadSources && fileId != null && fileMgmt.files.some(f => f.id === fileId);

  // A single website's preview follows its source: the sync state as it is
  // now, and the page's new copy once a changed page is indexed.
  const { previewPage, showPreviewModal, refreshWebsitePreview } = webTools;
  const website = previewPage?.websiteId ? webSources.find(s => s.id === previewPage.websiteId) : undefined;
  const websitePage = website && singlePageOf({ kind: 'web', source: website }, fileMgmt.files.filter(f => f.webSourceId === website.id));
  const shownId = previewPage?.fileId;
  const newCopy = showPreviewModal && shownId && websitePage && websitePage.id !== shownId ? websitePage : undefined;
  const newCopyId = newCopy?.id;
  useEffect(() => {
    if (!newCopy || !shownId) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    const read = async (retries: number) => {
      const shown = await refreshWebsitePreview(shownId, newCopy);
      if (!shown && !stopped && retries > 0) timer = setTimeout(() => void read(retries - 1), COPY_RETRY_MS);
    };
    void read(COPY_RETRIES);
    return () => { stopped = true; clearTimeout(timer); };
    // The list is polled: only another copy is read, not the same one in a new list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [newCopyId, shownId, refreshWebsitePreview]);

  return (
    <>
      <Suspense fallback={null}>
        {/* A text source — and a document's extracted text — opens read-only in
            the text editor's window, the PDF preview's twin (TextSourceModal.tsx). */}
        {webTools.showPreviewModal && webTools.previewPage && <TextSourceViewer
          show={webTools.showPreviewModal}
          onClose={() => webTools.setShowPreviewModal(false)}
          fileId={webTools.previewPage.fileId}
          fileName={webTools.previewPage.title}
          content={webTools.previewPage.content}
          format={webTools.previewPage.format ?? 'markdown'}
          extractedFrom={webTools.previewPage.extractedFrom}
          origin={webTools.previewPage.origin}
          canDownload={webTools.previewPage.ownFile === true || mayDownload(webTools.previewPage.fileId)}
          downloadPath={webTools.previewPage.downloadPath}
          websiteSync={website && websiteSync(website, syncingWebSourceIds.has(website.id), manageSources ? () => syncWebSourceNow(website.id) : undefined)}
          back={webTools.previewPage.back && {
            trail: webTools.previewPage.back.trail,
            onBack: () => { webTools.setShowPreviewModal(false); webTools.previewPage?.back?.onBack(); },
          }}
        />}
      </Suspense>

      {webTools.showWebResults && currentKb && (
        <Suspense fallback={<div className="fixed inset-0 z-50 flex items-center justify-center bg-scrim/50"><Loader2 className="animate-spin text-white" /></div>}>
          <WebResultsEditor
            results={webTools.searchResults.map(r => ({ ...r, content: r.content ?? '' }))}
            selectedUrls={webTools.selectedPages}
            onToggleSelection={(url) => {
              const next = new Set(webTools.selectedPages);
              if (next.has(url)) next.delete(url);
              else next.add(url);
              webTools.setSelectedPages(next);
            }}
            onToggleSelectAll={() => {
              const list = webTools.searchResults;
              if (webTools.selectedPages.size === list.length) {
                webTools.setSelectedPages(new Set());
              } else {
                webTools.setSelectedPages(new Set(list.map(r => r.url)));
              }
            }}
            onAddSources={webTools.handleAddSources}
            onClose={() => webTools.setShowWebResults(false)}
            onUpdateResult={webTools.handleUpdateWebResult}
            onStartEdit={webTools.handleStartEditWebResult}
          />
        </Suspense>
      )}

      <Suspense fallback={null}>
        {webTools.showPdfPreview && <PdfPreviewModal
          show={webTools.showPdfPreview}
          onClose={() => webTools.setShowPdfPreview(false)}
          fileId={webTools.pdfPreview?.fileId || ''}
          fileName={webTools.pdfPreview?.fileName || ''}
          page={webTools.pdfPreview?.page || 1}
          downloadPath={webTools.pdfPreview?.downloadPath}
          highlights={webTools.pdfPreview?.focus?.highlights}
          pages={webTools.pdfPreview?.focus?.pages}
          canDownload={webTools.pdfPreview?.downloadPath != null || mayDownload(webTools.pdfPreview?.fileId)}
          back={webTools.pdfPreview?.back && {
            trail: webTools.pdfPreview.back.trail,
            onBack: () => { webTools.setShowPdfPreview(false); webTools.pdfPreview?.back?.onBack(); },
          }}
        />}
      </Suspense>

      <Suspense fallback={null}>
        {webTools.mediaPreview && <MediaPreviewModal
          show
          onClose={webTools.closeMediaPreview}
          fileId={webTools.mediaPreview.fileId}
          fileName={webTools.mediaPreview.fileName}
          kind={webTools.mediaPreview.kind}
          userFileId={webTools.mediaPreview.userFileId}
          canDownload={webTools.mediaPreview.userFileId != null || mayDownload(webTools.mediaPreview.fileId)}
          back={webTools.mediaPreview.back && {
            trail: webTools.mediaPreview.back.trail,
            onBack: () => { webTools.closeMediaPreview(); webTools.mediaPreview?.back?.onBack(); },
          }}
        />}
      </Suspense>

      <Suspense fallback={null}>
        {webTools.showTabularModal && currentKb && <TablePreviewDialog
          show={webTools.showTabularModal}
          onClose={() => webTools.setShowTabularModal(false)}
          kbId={currentKb.id}
          fileId={webTools.tabularFile?.fileId || ''}
          fileName={webTools.tabularFile?.fileName || ''}
          canDownload={mayDownload(webTools.tabularFile?.fileId)}
          // Live from the polled file list, so the preview loads by itself
          // once an ingest that was still running finishes.
          status={fileMgmt.files.find(f => f.id === webTools.tabularFile?.fileId)?.status}
          back={webTools.tabularFile?.back && {
            trail: webTools.tabularFile.back.trail,
            onBack: () => { webTools.setShowTabularModal(false); webTools.tabularFile?.back?.onBack(); },
          }}
        />}
      </Suspense>
    </>
  );
}
