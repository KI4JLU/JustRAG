import React, { memo, useState, useCallback, useEffect, useMemo } from 'react';
import type { ConfluenceSource, FileEntry } from '../../types';
import { useKbCore } from '../../contexts/KbCoreContext';
import { useKbData } from '../../contexts/KbDataContext';
import { useTheme } from '../../contexts/ThemeContext';
import { Check, CheckCheck, Trash2 } from 'lucide-react';
import { Button, FileDropzone, SidebarPanel, SidebarSelectionBar, useWindowFileDrag } from '@ki4jlu/design-system';
import { useModalContext } from '../../contexts/ModalContext';
import '../shell/sidebar-primitives.css';
import { SourceDetailsModal } from './SourceDetailsModal';
import { displayedRssFeed, displayedWebSource, sourceDetailsTitle, type SyncedSourceTarget } from './sourceDetails';
import { closeSourceDetails, openSourceDetails, useSourceDetails } from '../../hooks/sourceDetails';
import { SourcesSection } from '../sidebar/SourcesSection';
import { SourcesHeader } from './SourcesHeader';
import { SourcesGrid } from '../sidebar/SourcesGrid';
import type { SourceType } from '../sidebar/SourcesGrid';
import { CrawlModal } from '../sidebar/CrawlModal';
import { RssModal } from '../sidebar/RssModal';
import { TextSourceModal } from '../sidebar/TextSourceModal';
import { ConfluenceModal } from '../sidebar/ConfluenceModal';
import { GitRepoModal } from '../sidebar/GitRepoModal';
import { useKbSourceRights } from '../../hooks/useKbSourceRights';
import { deleteTargets, filterKeepsFiles, filterKeys, filterUpdate, liveSelection, selectableKeys, type SourceKey } from '../sidebar/sourceSelection';
import './SourcesPanel.css';
import { useToast } from '../../contexts/ToastContext';
import { addLibraryFilesToKb, notifyLibraryChanged } from '../../hooks/useLibraryFiles';
import { FILE_AND_LIBRARY_DRAG_TYPES, LIBRARY_DRAG_TYPE, parseLibraryDrag } from '../files/libraryDrag';
import { fillTemplate } from '../../utils/sourceDisplay';
import { confluenceSourceTitle } from './sourceDetails';
import { userErrorMessage } from '../../utils/userErrors';

/** The longest name a source can be given (the API's limit). */
const MAX_SOURCE_NAME = 200;

/** How long the row of a dropped, already-added source stays marked. */
const SOURCE_HIGHLIGHT_MS = 2400;

const SourcesPanelComp: React.FC = () => {
    const { t } = useTheme();
    const { currentKb } = useKbCore();
    const { showConfirm, showPrompt } = useModalContext();
    const {
        fileMgmt, webTools,
        rssFeeds, rssLoading, addRssFeed, updateRssFeed, deleteRssFeeds, pollFeedNow, pollingFeedIds,
        confluenceSources, updateConfluenceSource, deleteConfluenceSources, syncConfluenceNow,
        confluenceConnection, confluenceLoading,
        gitRepoSources, gitRepoLoading, addGitRepoSource, updateGitRepoSource, deleteGitRepoSources, syncGitRepoNow,
        webSources, updateWebSource, deleteWebSources, syncWebSourceNow, syncingWebSourceIds,
        saveConfluenceConnection, addConfluenceSource,
        fetchConfluenceSpaces, fetchConfluenceSpacePages, fetchConfluencePageChildren, fetchConfluenceAllSpacePages,
    } = useKbData();

    const {
        files, uploads, filesLoaded, fileInputRef,
        handleToggleFilesSelection,
        handleDownloadFile, handleDeleteFile, deleteFiles, handleFileUpload,
        retryFile,
        textSourceTitle, setTextSourceTitle,
        textSourceContent, setTextSourceContent,
        handleTextSourceAdd, uploadFiles,
    } = fileMgmt;

    const {
        setToolTab, toolInput, setToolInput,
        crawlMaxPages, setCrawlMaxPages,
        toolLoading, handleToolSubmit, crawlResults, searchResults,
        handlePreviewSource,
        webResearchRunning, webResearchStatus, webResearchProgress, webResearchCanCancel, handleCancelWebResearch,
        setShowWebResults, sourcesAddedCount,
    } = webTools;

    // What the caller may do with the sources (backend capabilities, see
    // kbSourceRights). A control they cannot use is not rendered at all. The
    // panel itself is mounted only with seeSources (AppFrame).
    //  - addSources: the add grid, the upload dropzone, the window drag. The
    //    backend's add routes take a global KB like any other (only its file
    //    limit differs), so the KB kind is no extra condition.
    //  - manageSources: delete, retry, sync, pause, schedule.
    //  - previewSources: the preview on click and on hover.
    //  - downloadSources: download.
    const { addSources: canAdd, manageSources: canManage, previewSources: canPreview, downloadSources: canDownload } = useKbSourceRights();
    // Files dragged anywhere over the topic view — from the OS, or a library
    // file from the Dateien side panel — turn the source list into a dropzone.
    const fileDragActive = useWindowFileDrag(canAdd, FILE_AND_LIBRARY_DRAG_TYPES);
    const toast = useToast();
    // The row a drop of an existing source points at, marked for a moment
    // (`at` restarts the mark when the same file is dropped again).
    const [highlighted, setHighlighted] = useState<{ id: string; at: number } | null>(null);
    useEffect(() => {
        if (!highlighted) return;
        const timer = setTimeout(() => setHighlighted(null), SOURCE_HIGHLIGHT_MS);
        return () => clearTimeout(timer);
    }, [highlighted]);
    // A library file dropped here becomes a source without a re-upload; one
    // that already is a source adds nothing.
    const addLibraryFile = useCallback(async (data: string) => {
        const file = parseLibraryDrag(data);
        if (!file || !currentKb) return;
        try {
            const res = await addLibraryFilesToKb(currentKb.id, [file.id]);
            if (res.added.length) toast.success(fillTemplate(t('filesAddedAsSource'), { name: file.name }));
            else if (res.skipped.some(sk => sk.reason === 'already_in_kb')) {
                toast.info(fillTemplate(t('filesAlreadySource'), { name: file.name }));
                // No duplicate: the row it already has is marked instead.
                const existing = fileMgmt.files.find(f => f.userFileId === file.id);
                if (existing) setHighlighted({ id: existing.id, at: Date.now() });
            }
            else toast.error(t('filesTopicFull'));
            void fileMgmt.fetchFiles(currentKb.id);
            notifyLibraryChanged();
        } catch (err) {
            toast.error(userErrorMessage(err, t));
        }
    }, [currentKb, fileMgmt, t, toast]);
    // A replace elsewhere (Dateien, a source's menu) adds and removes copies here.
    const { fetchFiles } = fileMgmt;
    const kbIdForRefresh = currentKb?.id;
    useEffect(() => {
        if (!kbIdForRefresh) return;
        const onChange = (event: Event) => {
            if ((event as CustomEvent<string>).detail !== kbIdForRefresh) void fetchFiles(kbIdForRefresh);
        };
        window.addEventListener('jlu:library-changed', onChange);
        return () => window.removeEventListener('jlu:library-changed', onChange);
    }, [fetchFiles, kbIdForRefresh]);
    // A KB with no sources at all keeps the dropzone as its list (the empty
    // topic view placeholder); it opens the file picker on click / Enter too.
    const noSourcesYet = canAdd && filesLoaded && files.length === 0 && uploads.length === 0
        && rssFeeds.length === 0 && confluenceSources.length === 0 && gitRepoSources.length === 0 && webSources.length === 0;
    const handleOpenWebResults = useCallback(() => setShowWebResults(true), [setShowWebResults]);

    const [activeSourceModal, setActiveSourceModal] = useState<SourceType | null>(null);
    // The open details dialog (hooks/sourceDetails): kind + id, resolved
    // against the live lists so a sync that lands meanwhile shows.
    const detailsRef = useSourceDetails();
    // A dialog left open must not reappear when the user comes back to this KB.
    useEffect(() => closeSourceDetails, []);
    /** Asks for a name of the source's own; an empty one goes back to the automatic name. */
    const renameConfluenceSource = useCallback(async (source: ConfluenceSource) => {
        const current = confluenceSourceTitle(source);
        const name = await showPrompt(t('sourceNamePrompt'), current, t('rename'), {
            validate: (v) => (v.trim().length > MAX_SOURCE_NAME ? t('sourceNameTooLong') : null),
        });
        if (name === null || name.trim() === current) return;
        updateConfluenceSource(source.id, { displayName: name.trim() });
    }, [showPrompt, t, updateConfluenceSource]);
    const viewingSource: SyncedSourceTarget | null = (() => {
        if (!detailsRef) return null;
        if (detailsRef.kind === 'rss') {
            const source = rssFeeds.find(f => f.id === detailsRef.id);
            return source ? { kind: 'rss', source: displayedRssFeed(source, pollingFeedIds.has(source.id)) } : null;
        }
        if (detailsRef.kind === 'confluence') {
            const source = confluenceSources.find(c => c.id === detailsRef.id);
            return source ? { kind: 'confluence', source } : null;
        }
        if (detailsRef.kind === 'web') {
            const source = webSources.find(w => w.id === detailsRef.id);
            return source ? { kind: 'web', source: displayedWebSource(source, syncingWebSourceIds.has(source.id)) } : null;
        }
        const source = gitRepoSources.find(g => g.id === detailsRef.id);
        return source ? { kind: 'git', source } : null;
    })();
    // The entries of a source: its files name the source they came from
    // (rssFeedId, confluenceSourceId, gitRepoSourceId, webSourceId).
    const sourceFiles = (target: SyncedSourceTarget): FileEntry[] =>
        target.kind === 'rss' ? files.filter(f => f.rssFeedId === target.source.id)
        : target.kind === 'confluence' ? files.filter(f => f.confluenceSourceId === target.source.id)
        : target.kind === 'web' ? files.filter(f => f.webSourceId === target.source.id)
        : files.filter(f => f.gitRepoSourceId === target.source.id);

    // A synced entry opens in its preview like any source (the stored copy:
    // RSS items and Confluence pages as Markdown, git files as text whatever
    // their extension, a Confluence attachment by its type), with a link back
    // to the source's entry list.
    const openSyncedEntry = (file: FileEntry, from: SyncedSourceTarget) => {
        const ref = { kind: from.kind, id: from.source.id };
        handlePreviewSource(file, undefined, { back: { trail: [sourceDetailsTitle(from)], onBack: () => openSourceDetails(ref) } });
    };

    const handleSourceSelect = useCallback((type: SourceType) => {
        if (type === 'upload') {
            // Straight to the system file picker; the panel itself is the drop target.
            fileInputRef.current?.click();
            return;
        }
        if (type === 'confluence') {
            setActiveSourceModal('confluence');
            return;
        }
        if (type === 'gitrepo') {
            setActiveSourceModal('gitrepo');
            return;
        }
        if (type === 'crawl') {
            setToolTab(type);
        }
        setActiveSourceModal(type);
    }, [fileInputRef, setToolTab]);

    const closeSourceModal = useCallback(() => setActiveSourceModal(null), []);

    // Two modes over the list, both off by default, so the cards carry no
    // checkbox (sourceSelection.ts):
    //  - filter ("Auswählen"): opens with the current chat filter ticked;
    //    Confirm writes it, Cancel leaves the filter as it was.
    //  - remove (a card's "Entfernen"): opens with that card ticked, in the
    //    error colour; Remove asks once and deletes the ticked sources.
    const [mode, setMode] = useState<{ kind: 'filter' | 'remove'; keys: Set<SourceKey> } | null>(null);
    // Another KB's list is a different set of rows: leave the mode.
    const [modeKbId, setModeKbId] = useState(currentKb.id);
    if (currentKb.id !== modeKbId) {
        setModeKbId(currentKb.id);
        setMode(null);
    }
    // Every row of the list, synced sources included, in both modes.
    const synced = useMemo(() => ({ confluence: confluenceSources, git: gitRepoSources, web: webSources }), [confluenceSources, gitRepoSources, webSources]);
    const startSelection = useCallback(
        () => setMode({ kind: 'filter', keys: new Set(filterKeys(files, rssFeeds, synced)) }),
        [files, rssFeeds, synced],
    );
    const startRemoval = useCallback((key: SourceKey) => setMode({ kind: 'remove', keys: new Set([key]) }), []);
    const toggleSelected = useCallback((key: SourceKey, on: boolean) => {
        setMode(prev => {
            if (!prev) return prev;
            const keys = new Set(prev.keys);
            if (on) keys.add(key); else keys.delete(key);
            return { ...prev, keys };
        });
    }, []);
    const cancelMode = useCallback(() => setMode(null), []);
    const ticked = mode ? liveSelection(mode.keys, files, rssFeeds, synced) : [];
    const allKeys = selectableKeys(files, rssFeeds, synced);
    const allTicked = ticked.length > 0 && ticked.length === allKeys.length;
    const toggleAll = () => setMode(prev => prev && { ...prev, keys: allTicked ? new Set() : new Set(allKeys) });
    const confirmSelection = useCallback(() => {
        if (mode?.kind !== 'filter') return;
        const { select, deselect } = filterUpdate(mode.keys, files, rssFeeds, synced);
        handleToggleFilesSelection(select, true);
        handleToggleFilesSelection(deselect, false);
        setMode(null);
    }, [mode, files, rssFeeds, synced, handleToggleFilesSelection]);
    const removeSelected = useCallback(async () => {
        if (mode?.kind !== 'remove') return;
        const { fileIds, feedIds, confluenceIds, gitIds, webIds } = deleteTargets(
            mode.keys, files, rssFeeds, synced,
        );
        const count = fileIds.length + feedIds.length + confluenceIds.length + gitIds.length + webIds.length;
        if (count === 0) return;
        const message = t('confirmRemoveSources').replace('{count}', String(count))
            + (feedIds.length > 0 ? ` ${t('deleteRssFeedConfirm')}` : '')
            + (confluenceIds.length + gitIds.length > 0 ? ` ${t('removeSyncedSourcesNote')}` : '');
        if (!await showConfirm(message, t('removeSelected'), { tone: 'destructive', confirmLabel: t('removeSource') })) return;
        setMode(null);
        // In turn, not in parallel: removing a feed re-reads the file list,
        // and a read that lands before a file's DELETE would bring it back.
        await deleteFiles(fileIds);
        await deleteRssFeeds(feedIds);
        await deleteConfluenceSources(confluenceIds);
        await deleteGitRepoSources(gitIds);
        await deleteWebSources(webIds);
    }, [mode, files, rssFeeds, synced, showConfirm, t, deleteFiles, deleteRssFeeds, deleteConfluenceSources, deleteGitRepoSources, deleteWebSources]);

    // Close modal when sources are successfully added.
    // Adjust-state-during-render pattern (react.dev "You Might Not Need an Effect"):
    // compare against the previous value instead of reacting in an effect.
    const [prevSourcesAddedCount, setPrevSourcesAddedCount] = useState(sourcesAddedCount);
    if (sourcesAddedCount !== prevSourcesAddedCount) {
        setPrevSourcesAddedCount(sourcesAddedCount);
        if (sourcesAddedCount > 0) setActiveSourceModal(null);
    }

    return (
        <>
            {/* The same frame as the history column (DS SidebarPanel): fixed
                head — web search, source types, retry-all — and only
                the source list below it scrolls. */}
            <SidebarPanel
                head={(
                    <>
                        {canAdd && (
                            <SourcesGrid
                                onSelect={handleSourceSelect}
                                webSearch={{
                                    toolInput,
                                    setToolInput,
                                    toolLoading,
                                    onSubmit: handleToolSubmit,
                                    setToolTab,
                                    webResearchRunning,
                                    webResearchStatus,
                                    webResearchProgress,
                                    webResearchCanCancel,
                                    onCancelWebResearch: handleCancelWebResearch,
                                    hasResults: searchResults.length > 0 || crawlResults.length > 0,
                                    onOpenWebResults: handleOpenWebResults,
                                }}
                            />
                        )}
                        <SourcesHeader />
                        {mode?.kind === 'filter' && (
                            <SidebarSelectionBar
                                iconSlot="badge"
                                aria-label={t('selectSources')}
                                countLabel={t('selectedCount').replace('{count}', String(ticked.length))}
                                onCancel={cancelMode}
                                cancelLabel={t('cancel')}
                            >
                                <Button
                                    variant="ghost"
                                    size="icon"
                                    onClick={toggleAll}
                                    aria-label={allTicked ? t('deselectAll') : t('selectAll')}
                                    title={allTicked ? t('deselectAll') : t('selectAll')}
                                    aria-pressed={allTicked}
                                >
                                    <CheckCheck size={16} aria-hidden="true" />
                                </Button>
                                {/* A turn needs at least one file
                                    (chatSourceSelection), so a filter that
                                    leaves none is not one to confirm. */}
                                <Button
                                    variant="ghost"
                                    size="icon"
                                    onClick={confirmSelection}
                                    disabled={!filterKeepsFiles(mode.keys, files, rssFeeds, synced)}
                                    aria-label={t('confirmSourceSelection')}
                                    title={t('confirmSourceSelection')}
                                >
                                    <Check size={16} aria-hidden="true" />
                                </Button>
                            </SidebarSelectionBar>
                        )}
                        {mode?.kind === 'remove' && (
                            <SidebarSelectionBar
                                iconSlot="badge"
                                aria-label={t('removeSources')}
                                countLabel={t('selectedCount').replace('{count}', String(ticked.length))}
                                onCancel={cancelMode}
                                cancelLabel={t('cancel')}
                            >
                                <Button
                                    variant="ghost-destructive"
                                    size="icon"
                                    onClick={removeSelected}
                                    disabled={ticked.length === 0}
                                    aria-label={t('removeSelected')}
                                    title={t('removeSelected')}
                                >
                                    <Trash2 size={16} aria-hidden="true" />
                                </Button>
                            </SidebarSelectionBar>
                        )}
                    </>
                )}
            >
                {fileDragActive || noSourcesYet ? (
                    <FileDropzone
                        id="sources-dropzone"
                        // 10px below the source buttons — the grid's own gap
                        // (the head's 4px bottom inset + 6px).
                        className="mt-1.5 h-[calc(100%-0.375rem)] min-h-48"
                        title={fileDragActive ? t('dropFilesHere') : t('dropzoneTitle')}
                        hint={t('dropzoneTypes')}
                        onFiles={uploadFiles}
                        dataType={LIBRARY_DRAG_TYPE}
                        onData={(data) => { void addLibraryFile(data); }}
                        onBrowse={() => fileInputRef.current?.click()}
                        aria-label={t('uploadFile')}
                    />
                ) : (
                <SourcesSection
                    files={files}
                    highlightedFileId={highlighted?.id}
                    uploads={uploads}
                    onPreviewSource={handlePreviewSource}
                    selection={mode?.keys ?? null}
                    selectionTone={mode?.kind === 'remove' ? 'destructive' : 'default'}
                    onStartSelection={startSelection}
                    onStartRemoval={startRemoval}
                    onToggleSelected={toggleSelected}
                    onDownloadFile={handleDownloadFile}
                    canManage={canManage}
                    canAdd={canAdd}
                    canPreview={canPreview}
                    canDownload={canDownload}
                    rssFeeds={rssFeeds}
                    pollingFeedIds={pollingFeedIds}
                    onUpdateRssFeed={updateRssFeed}
                    onPollFeedNow={pollFeedNow}
                    onViewSource={(target) => openSourceDetails({ kind: target.kind, id: target.source.id })}
                    confluenceSources={confluenceSources}
                    onUpdateConfluenceSource={updateConfluenceSource}
                    onSyncConfluenceNow={syncConfluenceNow}
                    onRetryFile={retryFile}
                    gitRepoSources={gitRepoSources}
                    onUpdateGitRepoSource={updateGitRepoSource}
                    onSyncGitRepoNow={syncGitRepoNow}
                    webSources={webSources}
                    syncingWebSourceIds={syncingWebSourceIds}
                    onUpdateWebSource={updateWebSource}
                    onSyncWebSourceNow={syncWebSourceNow}
                />
                )}
            </SidebarPanel>

            <input
                type="file"
                ref={fileInputRef}
                className="sidebar-left__hidden-file-input"
                onChange={handleFileUpload}
                // No `accept` list: the hint names the kinds that work, the
                // server decides and explains a refusal (unsupported_file_type).
                multiple
            />

            {viewingSource && (
                <SourceDetailsModal
                    target={viewingSource}
                    files={sourceFiles(viewingSource)}
                    onDeleteFile={canManage ? handleDeleteFile : undefined}
                    // Like a file row in the list: the preview needs the download right.
                    onOpenFile={canPreview ? (file) => { closeSourceDetails(); openSyncedEntry(file, viewingSource); } : undefined}
                    onSync={canManage ? () => {
                        const id = viewingSource.source.id;
                        return Promise.resolve(
                            viewingSource.kind === 'rss' ? pollFeedNow(id)
                            : viewingSource.kind === 'confluence' ? syncConfluenceNow(id)
                            : viewingSource.kind === 'web' ? syncWebSourceNow(id)
                            : syncGitRepoNow(id),
                        );
                    } : undefined}
                    // Only a Confluence source can be given a name; the others take theirs from the remote.
                    onRename={canManage && viewingSource.kind === 'confluence'
                        ? () => { void renameConfluenceSource(viewingSource.source); }
                        : undefined}
                    onClose={closeSourceDetails}
                />
            )}

            <CrawlModal
                show={activeSourceModal === 'crawl'}
                onClose={closeSourceModal}
                toolLoading={toolLoading}
                onToolSubmit={(url: string) => handleToolSubmit('crawl', url)}
                crawlMaxPages={crawlMaxPages}
                setCrawlMaxPages={setCrawlMaxPages}
                crawlResults={crawlResults}
                onOpenWebResults={handleOpenWebResults}
            />
            <RssModal
                show={activeSourceModal === 'rss'}
                onClose={closeSourceModal}
                rssLoading={rssLoading}
                onAddRssFeed={addRssFeed}
            />
            <ConfluenceModal
                show={activeSourceModal === 'confluence'}
                onClose={closeSourceModal}
                confluenceConnection={confluenceConnection}
                confluenceLoading={confluenceLoading}
                onSaveConnection={saveConfluenceConnection}
                onAddSource={(data) => {
                    if (confluenceConnection?.connection?.id) {
                        addConfluenceSource({ ...data, connectionId: confluenceConnection.connection.id });
                    }
                }}
                fetchSpaces={fetchConfluenceSpaces}
                fetchSpacePages={fetchConfluenceSpacePages}
                fetchPageChildren={fetchConfluencePageChildren}
                fetchAllSpacePages={fetchConfluenceAllSpacePages}
            />
            <GitRepoModal
                kbId={currentKb.id}
                show={activeSourceModal === 'gitrepo'}
                onClose={closeSourceModal}
                loading={gitRepoLoading}
                onAdd={addGitRepoSource}
            />
            {activeSourceModal === 'text' && <TextSourceModal
                key={currentKb.id}
                show
                onClose={closeSourceModal}
                onTextSourceAdd={handleTextSourceAdd}
                textSourceTitle={textSourceTitle}
                setTextSourceTitle={setTextSourceTitle}
                textSourceContent={textSourceContent}
                setTextSourceContent={setTextSourceContent}
            />}
        </>
    );
};

export const SourcesPanel = memo(SourcesPanelComp);
