import { useState, useRef, useCallback, useMemo, useEffect } from 'react';
import type { PreviewBack } from '../components/preview/PreviewHeader';
import axios from 'axios';
import type { FileEntry, KnowledgeBase } from '../types';
import { crawlRecord } from '../utils/crawlRecord';
import { API_BASE_URL, authFetch } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import { parseSseStream } from '../utils/sseParser';
import { previewKindOf } from '../utils/previewKind';
import { withTruncationNote } from '../utils/previewText';
import { httpErrorFrom, userErrorMessage } from '../utils/userErrors';
import type { MediaKind } from '../components/preview/MediaPreviewModal';
import type { PdfFocus } from '../utils/passageMarks';

interface UseWebToolsParams {
  currentKb: KnowledgeBase | null;
  fetchFiles: (kbId: string) => Promise<void>;
  /** The KB's file list: a preview opened by id (a citation, a search hit) reads the stored MIME type from it. */
  files?: FileEntry[];
}

/** Where a preview was opened from, for its back link. */
export interface PreviewOptions {
  back?: PreviewBack;
}

export function useWebTools({ currentKb, fetchFiles, files = [] }: UseWebToolsParams) {
  const { language, t } = useTheme();
  const toast = useToast();
  const [toolTab, setToolTab] = useState<'websearch' | 'crawl' | 'research' | 'rss'>('websearch');
  const [toolInput, setToolInput] = useState('');
  const [crawlMaxPages, setCrawlMaxPages] = useState(1);
  const [searchResultsCount, setSearchResultsCount] = useState(5);
  const [crawlResults, setCrawlResults] = useState<{ title: string; content: string; url: string; isEdited?: boolean }[]>([]);
  // The crawl's start URL: its pages are recorded as one crawl (the library lists it as one entry).
  const [crawlStartUrl, setCrawlStartUrl] = useState('');
  const [searchResults, setSearchResults] = useState<{ title: string; snippet: string; url: string; content?: string; isEdited?: boolean }[]>([]);
  const [selectedPages, setSelectedPages] = useState<Set<string>>(new Set());
  // `fileId`: the file shown, so the download can be tied to its topic.
  // `ownFile`: the caller's own library file (a chat attachment), which they may always download.
  const [previewPage, setPreviewPage] = useState<{ title: string; content: string; url: string; format?: 'markdown' | 'text'; back?: PreviewBack; extractedFrom?: string; origin?: string; fileId?: string; ownFile?: boolean; downloadPath?: string } | null>(null);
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
  const [sourcesAddedCount, setSourcesAddedCount] = useState(0);

  const [webResearchRunning, setWebResearchRunning] = useState(false);
  const [webResearchStatus, setWebResearchStatus] = useState<string | null>(null);
  const [webResearchProgress, setWebResearchProgress] = useState<{ step: number; total: number }>({ step: 0, total: 10 });
  const webResearchAbortRef = useRef<AbortController | null>(null);
  const statusClearTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  // Cleanup timer on unmount
  useEffect(() => {
    return () => {
      clearTimeout(statusClearTimerRef.current);
    };
  }, []);

  const handleWebResearch = useCallback(async () => {
    if (!currentKb || !toolInput.trim()) return;

    const abortController = new AbortController();
    webResearchAbortRef.current = abortController;
    setWebResearchRunning(true);
    setWebResearchStatus(t('researchSearching'));
    setWebResearchProgress({ step: 0, total: 10 });

    try {
      const response = await authFetch(`${API_BASE_URL}/api/kb/${currentKb.id}/web-research?stream=true`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({
          topic: toolInput.trim(),
          language,
          maxSteps: 10,
        }),
        signal: abortController.signal,
      });

      if (!response.ok) throw await httpErrorFrom(response);

      const reader = response.body?.getReader();
      if (!reader) throw new Error('No response body');

      await parseSseStream(reader, {
        onEvent: (data: unknown) => {
          const event = data as Record<string, unknown>;

          if (event.stepNumber !== undefined && event.totalSteps !== undefined) {
            setWebResearchProgress({ step: event.stepNumber as number, total: event.totalSteps as number });
          }

          switch (event.type) {
            case 'searching':
              setWebResearchStatus(t('researchSearching'));
              break;
            case 'web_fetching':
            case 'reading':
              setWebResearchStatus(t('researchReading'));
              break;
            case 'synthesizing':
              setWebResearchStatus(t('researchSynthesizing'));
              break;
            case 'generating_report':
              setWebResearchStatus(t('researchGenerating'));
              break;
            case 'complete':
              setWebResearchStatus(t('researchComplete'));
              break;
            case 'file_created':
              fetchFiles(currentKb.id);
              break;
            case 'error':
              // The frame's message is the backend's own text: never shown.
              setWebResearchStatus(t('webResearchFailed'));
              break;
          }
        },
      });

      setToolInput('');
    } catch (err: unknown) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        setWebResearchStatus(t('researchCancelled'));
      } else {
        console.error('Web research failed:', err);
        const msg = userErrorMessage(err, t, { fallbackKey: 'webResearchFailed' });
        setWebResearchStatus(msg);
        toast.error(msg);
      }
    } finally {
      setWebResearchRunning(false);
      webResearchAbortRef.current = null;
      clearTimeout(statusClearTimerRef.current);
      statusClearTimerRef.current = setTimeout(() => {
        setWebResearchStatus(null);
        statusClearTimerRef.current = undefined;
      }, 3000);
    }
  }, [currentKb, toolInput, language, t, toast, fetchFiles]);

  const handleCancelWebResearch = useCallback(() => {
    if (webResearchAbortRef.current) {
      webResearchAbortRef.current.abort();
    }
  }, []);

  const handleToolSubmit = useCallback(async (tabOverride?: 'websearch' | 'crawl' | 'research' | 'rss', inputOverride?: string) => {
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
      } else if (tab === 'crawl') {
        // Async crawl: enqueue a job, then poll the status endpoint until
        // it reaches a terminal state. The crawl runs in a worker (not
        // the HTTP server) so Chromium doesn't block the request goroutine.
        const enqueueRes = await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/crawl`, {
          url: input, maxPages: crawlMaxPages,
        });
        const jobId: string | undefined = enqueueRes.data?.jobId;
        if (!jobId) {
          throw new Error('crawl: no jobId returned');
        }

        // Poll every 1.5s, up to 5 minutes. The worker writes a
        // "completed" state plus the pages list to Redis when done.
        type CrawlStatus = {
          state: 'active' | 'completed' | 'failed';
          progress?: { step?: string; current?: number; total?: number; message?: string };
          pages?: { title: string; url: string; content: string }[];
          error?: string;
        };

        const deadline = Date.now() + 5 * 60 * 1000;
        const pollInterval = 1500;
        let pages: { title: string; content: string; url: string }[] = [];

        while (Date.now() < deadline) {
          await new Promise(r => setTimeout(r, pollInterval));
          const statusRes = await axios.get<CrawlStatus>(
            `${API_BASE_URL}/api/kb/${currentKb.id}/crawl/status/${jobId}`,
          );
          const status = statusRes.data;
          if (status.state === 'completed') {
            pages = status.pages || [];
            break;
          }
          if (status.state === 'failed') {
            throw new Error(status.error || 'crawl failed');
          }
          // else: still active — loop
        }

        if (pages.length === 0 && Date.now() >= deadline) {
          throw new Error('crawl timed out after 5 minutes');
        }

        setCrawlResults(pages);
        setCrawlStartUrl(input);
        setSelectedPages(new Set(pages.map(p => p.url)));
        setShowWebResults(true);
      }
    } catch (err: unknown) {
      console.error(`${tab} failed:`, err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'taskFailed' }));
    } finally {
      setToolLoading(false);
    }
  }, [currentKb, toolInput, toolTab, handleWebResearch, searchResultsCount, language, crawlMaxPages, toast, t]);

  const handleAddSources = useCallback(async () => {
    if (!currentKb || (selectedPages.size === 0 && toolTab !== 'websearch')) return;
    if (toolTab === 'websearch' && selectedPages.size === 0) return;

    setToolLoading(true);

    try {
      let hadPartialFailure = false;
      if (toolTab === 'websearch') {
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
      } else {
        const pagesToAdd = crawlResults.filter(p => selectedPages.has(p.url));
        await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/add-sources`, {
          pages: pagesToAdd,
          ...crawlRecord(crawlStartUrl),
        });
        setCrawlResults([]);
      }
      setSelectedPages(new Set());
      setToolInput('');
      setShowWebResults(false);
      fetchFiles(currentKb.id);
      if (!hadPartialFailure) toast.success(t('sourcesAddedProcessing'));
      setSourcesAddedCount(c => c + 1);
    } catch (err: unknown) {
      console.error('Add sources failed:', err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'addSourcesFailed' }));
      // Pages before the failing one stay added (e.g. a full quota stops the
      // batch midway): show them.
      fetchFiles(currentKb.id);
    } finally {
      setToolLoading(false);
    }
  }, [currentKb, selectedPages, toolTab, searchResults, crawlResults, crawlStartUrl, fetchFiles, t, toast]);

  const handleUpdateWebResult = useCallback(async (url: string, newContent: string) => {
    if (toolTab === 'websearch') {
      setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content: newContent, isEdited: true } : r));
    } else {
      setCrawlResults(prev => prev.map(r => r.url === url ? { ...r, content: newContent, isEdited: true } : r));
    }
  }, [toolTab]);

  const handleStartEditWebResult = useCallback(async (url: string) => {
    const list = toolTab === 'websearch' ? searchResults : crawlResults;
    const item = list.find(r => r.url === url);
    if (!item) return;

    if (toolTab === 'websearch' && !item.content && currentKb) {
      setToolLoading(true);
      const searchItem = item as { title: string; snippet: string; url: string; content?: string; isEdited?: boolean };
      try {
        const res = await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/fetch-url`, { url, previewOnly: true });
        const content = res.data.content || searchItem.snippet || '';
        setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content } : r));
      } catch (err: unknown) {
        console.error('Failed to fetch full content, falling back to snippet:', err);
        const fallbackContent = searchItem.snippet || '';
        setSearchResults(prev => prev.map(r => r.url === url ? { ...r, content: fallbackContent } : r));
        toast.warning(t('contentFetchFallback'));
      } finally {
        setToolLoading(false);
      }
    }
  }, [toolTab, searchResults, crawlResults, currentKb, t, toast]);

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
  const fetchFileContent = useCallback(async (fileId: string, fileName: string, format: 'markdown' | 'text' = 'markdown', back?: PreviewBack, downloadPath?: string, origin?: string) => {
    try {
      const res = await axios.get(`${API_BASE_URL}${downloadPath ?? `/api/files/${fileId}/preview`}`, {
        responseType: 'text'
      });
      setPreviewPage({ title: fileName, content: res.data, url: '', format, back, origin, fileId, ownFile: downloadPath != null, downloadPath });
      setShowPreviewModal(true);
    } catch (err: unknown) {
      console.error('Failed to fetch file content:', err);
      toast.error(t('previewLoadError'));
    }
  }, [t, toast]);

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
        fetchFileContent(id, name, 'markdown', back, undefined, entry?.origin);
        break;
      case 'text':
        fetchFileContent(id, name, 'text', back, undefined, entry?.origin);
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
    crawlMaxPages, setCrawlMaxPages, searchResultsCount, setSearchResultsCount,
    crawlResults, searchResults, selectedPages, setSelectedPages, sourcesAddedCount,
    previewPage, showPreviewModal, setShowPreviewModal,
    pdfPreview, showPdfPreview, setShowPdfPreview,
    tabularFile, showTabularModal, setShowTabularModal,
    mediaPreview, closeMediaPreview,
    toolLoading, showWebResults, setShowWebResults,
    webResearchRunning, webResearchStatus, webResearchProgress,
    handleWebResearch, handleCancelWebResearch, handleToolSubmit,
    handleAddSources, handleUpdateWebResult, handleStartEditWebResult,
    handlePdfSourceOpen, handlePreviewSource, handlePreviewUserFile,
  }), [
    toolTab, toolInput, crawlMaxPages, searchResultsCount,
    crawlResults, searchResults, selectedPages, sourcesAddedCount,
    previewPage, showPreviewModal,
    pdfPreview, showPdfPreview,
    tabularFile, showTabularModal,
    mediaPreview, closeMediaPreview,
    toolLoading, showWebResults,
    webResearchRunning, webResearchStatus, webResearchProgress,
    handleWebResearch, handleCancelWebResearch, handleToolSubmit,
    handleAddSources, handleUpdateWebResult, handleStartEditWebResult,
    handlePdfSourceOpen, handlePreviewSource, handlePreviewUserFile
  ]);
}
