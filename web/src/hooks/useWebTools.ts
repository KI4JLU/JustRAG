import { useState, useRef, useCallback, useMemo, useEffect } from 'react';
import type { PreviewBack } from '../components/preview/PreviewHeader';
import axios from 'axios';
import type { FileEntry, KnowledgeBase } from '../types';
import { addWebsitesToKb, type WebsiteFailure } from '../utils/websiteLinks';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useWebResearch } from './useWebResearch';
import { useToast } from '../contexts/ToastContext';
import { previewKindOf } from '../utils/previewKind';
import { withTruncationNote } from '../utils/previewText';
import { userErrorMessage } from '../utils/userErrors';
import type { MediaKind } from '../components/preview/MediaPreviewModal';
import type { PdfFocus } from '../utils/passageMarks';
import { notifyLibraryChanged } from './useLibraryFiles';

interface UseWebToolsParams {
  currentKb: KnowledgeBase | null;
  fetchFiles: (kbId: string) => Promise<void>;
  /** The KB's file list: a preview opened by id (a citation, a search hit) reads the stored MIME type from it. */
  files?: FileEntry[];
}

/** Where a preview was opened from, for its back link. */
export interface PreviewOptions {
  back?: PreviewBack;
  /** The single-page website the file is: its preview shows the source's sync (read live by TopicModals). */
  websiteId?: string;
}

export function useWebTools({ currentKb, fetchFiles, files = [] }: UseWebToolsParams) {
  const { language, t } = useTheme();
  const toast = useToast();
  const [toolTab, setToolTab] = useState<'websearch' | 'research'>('websearch');
  const [toolInput, setToolInput] = useState('');
  const [searchResultsCount, setSearchResultsCount] = useState(5);
  const [searchResults, setSearchResults] = useState<{ title: string; snippet: string; url: string; content?: string; isEdited?: boolean }[]>([]);
  const [selectedPages, setSelectedPages] = useState<Set<string>>(new Set());
  // `fileId`: the file shown, so the download can be tied to its topic.
  // `ownFile`: the caller's own library file (a chat attachment), which they may always download.
  const [previewPage, setPreviewPage] = useState<{ title: string; content: string; url: string; format?: 'markdown' | 'text'; back?: PreviewBack; extractedFrom?: string; origin?: string; fileId?: string; ownFile?: boolean; downloadPath?: string; websiteId?: string } | null>(null);
  const [showPreviewModal, setShowPreviewModal] = useState(false);
  const [pdfPreview, setPdfPreview] = useState<{ fileId: string; fileName: string; page: number; back?: PreviewBack; downloadPath?: string; focus?: PdfFocus } | null>(null);
  const [showPdfPreview, setShowPdfPreview] = useState(false);
  const [tabularFile, setTabularFile] = useState<{ fileId: string; fileName: string; back?: PreviewBack } | null>(null);
  const [mediaPreview, setMediaPreview] = useState<{ fileId: string; fileName: string; kind: MediaKind; back?: PreviewBack; userFileId?: string } | null>(null);
  // Read at call time, so the handlers stay stable while the list polls.
  const filesRef = useRef(files);
  useEffect(() => { filesRef.current = files; }, [files]);
  const [showTabularModal, setShowTabularModal] = useState(false);
  const [toolLoading, setToolLoading] = useState(false);
  const [showWebResults, setShowWebResults] = useState(false);

  // Web research is a run of its own on the server (useWebResearch): the
  // tab may close, the report still ends up in the library and the topic.
  const research = useWebResearch({ currentKb, fetchFiles, language, t, onError: toast.error });
  const webResearchRunning = research.running;
  const webResearchStatus = research.status;
  const webResearchProgress = research.progress;
  const startResearch = research.start;

  const handleWebResearch = useCallback(async () => {
    if (await startResearch(toolInput)) setToolInput('');
  }, [startResearch, toolInput]);

  const handleCancelWebResearch = research.cancel;
  const webResearchCanCancel = research.canCancel;

  const handleToolSubmit = useCallback(async (tabOverride?: 'websearch' | 'research', inputOverride?: string) => {
    const input = inputOverride ?? toolInput;
    if (!currentKb || !input.trim()) return;
    const tab = tabOverride ?? toolTab;

    if (tab === 'research') {
      handleWebResearch();
      return;
    }

    setToolLoading(true);

    try {
      if (tab === 'websearch') {
        const res = await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/websearch`, {
          query: input, limit: searchResultsCount, language: language,
        });
        const results = res.data.results || [];
        setSearchResults(results);
        setSelectedPages(new Set(results.map((r: { url: string }) => r.url)));
        setShowWebResults(true);
      }
    } catch (err: unknown) {
      console.error(`${tab} failed:`, err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'taskFailed' }));
    } finally {
      setToolLoading(false);
    }
  }, [currentKb, toolInput, toolTab, handleWebResearch, searchResultsCount, language, toast, t]);

  // Each link becomes a source of its own (fetch-url): no crawl, no results
  // to pick from. `known`: the addresses the topic already has. Resolves with
  // the links that failed; the caller shows them.
  const openKbId = useRef(currentKb?.id);
  useEffect(() => { openKbId.current = currentKb?.id; }, [currentKb?.id]);
  const addWebsites = useCallback(async (urls: string[], known: string[]): Promise<WebsiteFailure[]> => {
    if (!currentKb) return [];
    const { added, already, failed } = await addWebsitesToKb(currentKb.id, urls, known, t);
    if (added.length > 0) {
      toast.success(added.length === 1 ? t('websiteAdded') : t('websitesAdded').replace('{count}', String(added.length)));
      // Closed and moved on to another topic meanwhile: that one's list stays.
      if (openKbId.current === currentKb.id) void fetchFiles(currentKb.id);
      notifyLibraryChanged(currentKb.id);
    }
    for (const url of already) toast.info(t('errorAlreadyInKb').replace('{name}', () => url));
    return failed;
  }, [currentKb, fetchFiles, t, toast]);

  const handleAddSources = useCallback(async () => {
    if (!currentKb || selectedPages.size === 0) return;

    setToolLoading(true);

    try {
      let hadPartialFailure = false;
      const selectedUrls = searchResults.filter(r => selectedPages.has(r.url));
      const editedResults = selectedUrls.filter(r => r.content);
      const resultsToFetch = selectedUrls.filter(r => !r.content);

      const requests = [];
      if (editedResults.length > 0) {
        requests.push(axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/add-sources`, { pages: editedResults }));
      }
      resultsToFetch.forEach(res => {
        requests.push(axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/fetch-url`, { url: res.url }));
      });

      if (requests.length > 0) {
        const results = await Promise.allSettled(requests);
        const failures = results.filter(r => r.status === 'rejected').length;
        if (failures === requests.length) {
          // All failed — treat as total failure, preserve selection
          const firstErr = results.find(r => r.status === 'rejected') as PromiseRejectedResult;
          throw firstErr.reason;
        }
        if (failures > 0) {
          hadPartialFailure = true;
          toast.warning(t('addSourcesPartialFail').replace('{count}', String(failures)));
        }
      }
      setSearchResults([]);
      setSelectedPages(new Set());
      setToolInput('');
      setShowWebResults(false);
      fetchFiles(currentKb.id);
      if (!hadPartialFailure) toast.success(t('sourcesAddedProcessing'));
    } catch (err: unknown) {
      console.error('Add sources failed:', err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'addSourcesFailed' }));
      // Pages before the failing one stay added (e.g. a full quota stops the
      // batch midway): show them.
      fetchFiles(currentKb.id);
    } finally {
      setToolLoading(false);
    }
  }, [currentKb, selectedPages, searchResults, fetchFiles, t, toast]);

  const handleUpdateWebResult = useCallback(async (url: string, newContent: string) => {
    setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content: newContent, isEdited: true } : r));
  }, []);

  const handleStartEditWebResult = useCallback(async (url: string) => {
    const item = searchResults.find(r => r.url === url);
    if (!item || item.content || !currentKb) return;

    setToolLoading(true);
    try {
      const res = await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/fetch-url`, { url, previewOnly: true });
      const content = res.data.content || item.snippet || '';
      setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content } : r));
    } catch (err: unknown) {
      console.error('Failed to fetch full content, falling back to snippet:', err);
      const fallbackContent = item.snippet || '';
      setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content: fallbackContent } : r));
      toast.warning(t('contentFetchFallback'));
    } finally {
      setToolLoading(false);
    }
  }, [searchResults, currentKb, t, toast]);

  // `focus`: only the cited pages, the passage marked (the source panel's full view).
  const handlePdfSourceOpen = useCallback((fileId: string, fileName: string, page: number, back?: PreviewBack, focus?: PdfFocus) => {
    setPdfPreview({ fileId, fileName, page, back, focus });
    setShowPdfPreview(true);
  }, []);

  const handleOpenTabular = useCallback((fileId: string, fileName: string, back?: PreviewBack) => {
    setTabularFile(back ? { fileId, fileName, back } : { fileId, fileName });
    setShowTabularModal(true);
  }, []);

  // `downloadPath` reads a file that is not a KB file (a chat attachment from the owner's library).
  const fetchFileContent = useCallback(async (fileId: string, fileName: string, format: 'markdown' | 'text' = 'markdown', back?: PreviewBack, downloadPath?: string, origin?: string, websiteId?: string) => {
    try {
      const res = await axios.get(`${API_BASE_URL}${downloadPath ?? `/api/files/${fileId}/preview`}`, {
        responseType: 'text'
      });
      setPreviewPage({ title: fileName, content: res.data, url: '', format, back, origin, fileId, ownFile: downloadPath != null, downloadPath, websiteId });
      setShowPreviewModal(true);
    } catch (err: unknown) {
      console.error('Failed to fetch file content:', err);
      toast.error(t('previewLoadError'));
    }
  }, [t, toast]);

  // A website fetched again is a new file: an open preview of `shownId`
  // shows its text from then on. One that cannot be read leaves the old text
  // and resolves to false.
  const refreshWebsitePreview = useCallback(async (shownId: string, file: FileEntry): Promise<boolean> => {
    try {
      const res = await axios.get(`${API_BASE_URL}/api/files/${file.id}/preview`, { responseType: 'text' });
      setPreviewPage(prev => (prev?.websiteId && prev.fileId === shownId
        ? { ...prev, title: file.name, content: res.data, fileId: file.id, origin: file.origin }
        : prev));
      return true;
    } catch (err: unknown) {
      console.error('Failed to refresh the website preview:', err);
      return false;
    }
  }, []);

  // A Word / slides / ODT / EPUB / TeX source: the text the server extracts
  // from it, in the text viewer (the download stays the original file).
  const fetchDocumentText = useCallback(async (fileId: string, fileName: string, back?: PreviewBack) => {
    try {
      const res = await axios.get<{ text: string; markdown: boolean }>(`${API_BASE_URL}/api/files/${fileId}/text`);
      setPreviewPage({
        title: fileName, content: res.data.text, url: '',
        format: res.data.markdown ? 'markdown' : 'text', back, extractedFrom: fileId, fileId,
      });
      setShowPreviewModal(true);
    } catch (err: unknown) {
      console.error('Failed to fetch document text:', err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' }));
    }
  }, [t, toast]);

  // Every way a source is opened lands here: the source list (a FileEntry),
  // a citation, a source card, the source panel and a search hit (an id and a
  // name; the MIME type is then read from the KB's file list when it has the
  // file). The kind is the shared decision (utils/previewKind), the one the
  // hover thumbnail reads too.
  const handlePreviewSource = useCallback((fileOrId: FileEntry | string, fileName?: string, options?: PreviewOptions) => {
    const entry = typeof fileOrId === 'string' ? filesRef.current.find(f => f.id === fileOrId) : fileOrId;
    const id = typeof fileOrId === 'string' ? fileOrId : fileOrId.id;
    const name = fileName ?? entry?.name ?? '';
    const back = options?.back;
    const kind = previewKindOf({ name, type: entry?.type });

    switch (kind) {
      case 'pdf':
        handlePdfSourceOpen(id, name, 1, back);
        break;
      case 'spreadsheet':
        handleOpenTabular(id, name, back);
        break;
      case 'markdown':
        fetchFileContent(id, name, 'markdown', back, undefined, entry?.origin, options?.websiteId);
        break;
      case 'text':
        fetchFileContent(id, name, 'text', back, undefined, entry?.origin, options?.websiteId);
        break;
      case 'document':
        fetchDocumentText(id, name, back);
        break;
      case 'image':
      case 'audio':
      case 'video':
        setMediaPreview({ fileId: id, fileName: name, kind, back });
        break;
      default:
        toast.info(t('previewNotSupported'));
    }
  }, [handlePdfSourceOpen, handleOpenTabular, fetchFileContent, fetchDocumentText, t, toast]);

  // A chat attachment: the caller's own user file, never a KB file (no KB
  // file id), so it loads from the owner-only library route. Its kind is the
  // same decision; Word-type documents and spreadsheets have no
  // library-side extraction yet and get the "no preview" toast.
  // Every attachment preview starts a new request generation: a slow text
  // fetch that finishes after a newer preview was asked for is dropped.
  const userFileRun = useRef(0);

  // The reader's own file (a chat attachment, a library file) as text the
  // server extracts: a document's text, a spreadsheet's rendered sheets.
  const fetchLibraryText = useCallback(async (id: string, name: string, downloadPath: string, run: number) => {
    try {
      const res = await axios.get<{ text: string; markdown: boolean; truncated?: boolean }>(`${API_BASE_URL}/api/library/files/${id}/text`);
      if (run !== userFileRun.current) return;
      setPreviewPage({
        title: name, content: withTruncationNote(res.data.text, res.data.truncated === true, res.data.markdown, t('previewTextTruncated')), url: '',
        format: res.data.markdown ? 'markdown' : 'text', extractedFrom: id, fileId: id, ownFile: true, downloadPath,
      });
      setShowPreviewModal(true);
    } catch (err: unknown) {
      if (run !== userFileRun.current) return;
      console.error('Failed to fetch library text:', err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' }));
    }
  }, [t, toast]);

  const handlePreviewUserFile = useCallback((file: { userFileId: string; name: string; mime?: string }) => {
    const { userFileId: id, name } = file;
    const downloadPath = `/api/library/files/${id}/download`;
    const run = ++userFileRun.current;
    const kind = previewKindOf({ name, type: file.mime });
    switch (kind) {
      case 'pdf':
        setPdfPreview({ fileId: id, fileName: name, page: 1, downloadPath });
        setShowPdfPreview(true);
        break;
      case 'markdown':
      case 'text':
        fetchFileContent(id, name, kind, undefined, downloadPath);
        break;
      case 'image':
      case 'audio':
      case 'video':
        setMediaPreview({ fileId: id, fileName: name, kind, userFileId: id });
        break;
      case 'document':
      case 'spreadsheet':
        // No KB copy to read from (a chat attachment has none): the server
        // extracts the text from the library file.
        void fetchLibraryText(id, name, downloadPath, run);
        break;
      default:
        toast.info(t('previewNotSupported'));
    }
  }, [fetchFileContent, fetchLibraryText, t, toast]);

  const closeMediaPreview = useCallback(() => setMediaPreview(null), []);

  return useMemo(() => ({
    toolTab, setToolTab, toolInput, setToolInput,
    searchResultsCount, setSearchResultsCount,
    searchResults, selectedPages, setSelectedPages,
    previewPage, showPreviewModal, setShowPreviewModal,
    pdfPreview, showPdfPreview, setShowPdfPreview,
    tabularFile, showTabularModal, setShowTabularModal,
    mediaPreview, closeMediaPreview,
    toolLoading, showWebResults, setShowWebResults,
    webResearchRunning, webResearchStatus, webResearchProgress, webResearchCanCancel,
    handleWebResearch, handleCancelWebResearch, handleToolSubmit,
    addWebsites, handleAddSources, handleUpdateWebResult, handleStartEditWebResult,
    handlePdfSourceOpen, handlePreviewSource, handlePreviewUserFile, refreshWebsitePreview,
  }), [
    toolTab, toolInput, searchResultsCount,
    searchResults, selectedPages,
    previewPage, showPreviewModal,
    pdfPreview, showPdfPreview,
    tabularFile, showTabularModal,
    mediaPreview, closeMediaPreview,
    toolLoading, showWebResults,
    webResearchRunning, webResearchStatus, webResearchProgress, webResearchCanCancel,
    handleWebResearch, handleCancelWebResearch, handleToolSubmit,
    addWebsites, handleAddSources, handleUpdateWebResult, handleStartEditWebResult,
    handlePdfSourceOpen, handlePreviewSource, handlePreviewUserFile, refreshWebsitePreview
  ]);
}
