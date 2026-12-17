import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { draftInput, type TemplateDraft } from './templateDraft';
import type { Summary, Template, TemplateBlock, TranscriptionApi } from './types';

/** The template a summary uses until another is chosen: the server's standard one. */
const DEFAULT_TEMPLATE_ID = 'legacy';
const STORAGE_KEY = 'transcriptionTemplate';

function readStoredTemplate(): string | null {
  try {
    return window.localStorage.getItem(STORAGE_KEY);
  } catch {
    // A private window or blocked storage: the choice is simply not remembered.
    return null;
  }
}

function storeTemplate(id: string): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, id);
  } catch {
    // Not remembered; nothing else depends on it.
  }
}

export interface SummaryController {
  templates: { status: 'loading' | 'ready' | 'error'; list: readonly Template[] };
  /** The chosen template; `null` while they load or when there is none. */
  template: Template | null;
  selectTemplate: (id: string) => void;
  /** Deletes one of the user's templates; `false` when the server would not. */
  deleteTemplate: (id: string) => Promise<boolean>;
  /**
   * Saves a draft as a template of the user's own (a new one, or a change of the one it was opened
   * from) and chooses it; `null` when the server would not.
   */
  saveTemplate: (draft: TemplateDraft) => Promise<Template | null>;
  /** The summary of the chosen template, if one was made in this view. */
  summary: Summary | null;
  status: 'idle' | 'generating' | 'failed';
  /**
   * Whether a summary can be written at all: always for a transcript of the user's; for the Export
   * tab's example only once the server can summarise it (`createSampleSummary`).
   */
  canGenerate: boolean;
  /**
   * „Vorschau testen": what the model writes for each AI section of a template being edited, in order;
   * `null` while the server cannot (`previewTemplate`).
   */
  previewTemplate: ((structure: TemplateBlock[]) => Promise<string[]>) | null;
  /** (Re)writes the summary of the chosen template. */
  generate: () => void;
}

/**
 * The summary of one finished transcript (all its files): the templates to choose from, the chosen one (remembered in the
 * browser) and the summaries written so far, one per template. Without a transcript (`null`, the Export tab's
 * example) the templates work as ever and the summary is of the example, kept only in this view. It
 * lives in the result view, so it stays when the tab changes.
 */
export function useSummary(api: TranscriptionApi, transcriptId: string | null): SummaryController {
  const [templates, setTemplates] = useState<SummaryController['templates']>({ status: 'loading', list: [] });
  const [chosen, setChosen] = useState<string | null>(readStoredTemplate);
  const [summaries, setSummaries] = useState<Record<string, Summary>>({});
  // Per template: one being written does not hide, or end, the wait for another.
  const [working, setWorking] = useState<Record<string, 'generating' | 'failed'>>({});
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    api
      .listTemplates(controller.signal)
      .then((list) => {
        if (!controller.signal.aborted) setTemplates({ status: 'ready', list });
      })
      .catch(() => {
        if (!controller.signal.aborted) setTemplates({ status: 'error', list: [] });
      });
    return () => controller.abort();
  }, [api]);

  const template =
    templates.list.find((one) => one.id === chosen) ??
    templates.list.find((one) => one.id === DEFAULT_TEMPLATE_ID) ??
    templates.list[0] ??
    null;

  const selectTemplate = useCallback((id: string) => {
    setChosen(id);
    storeTemplate(id);
  }, []);

  const deleteTemplate = useCallback(
    async (id: string): Promise<boolean> => {
      try {
        await api.deleteTemplate(id);
      } catch {
        return false;
      }
      if (alive.current) setTemplates((current) => ({ ...current, list: current.list.filter((one) => one.id !== id) }));
      return true;
    },
    [api],
  );

  const saveTemplate = useCallback(
    async (draft: TemplateDraft): Promise<Template | null> => {
      let saved: Template;
      try {
        saved = draft.id === null ? await api.createTemplate(draftInput(draft)) : await api.updateTemplate(draft.id, draftInput(draft));
      } catch {
        return null;
      }
      if (alive.current) {
        setTemplates((current) => ({
          ...current,
          list: current.list.some((one) => one.id === saved.id)
            ? current.list.map((one) => (one.id === saved.id ? saved : one))
            : [...current.list, saved],
        }));
        // As in the chooser: the template just saved is the one in use.
        setChosen(saved.id);
        storeTemplate(saved.id);
        // A summary written by an older version of it no longer says what the template does.
        setSummaries((current) => Object.fromEntries(Object.entries(current).filter(([id]) => id !== saved.id)));
      }
      return saved;
    },
    [api],
  );

  // The example's summary needs its own route; without it there is nothing to write.
  const canGenerate = transcriptId !== null || api.createSampleSummary !== undefined;

  const generate = useCallback(() => {
    if (!template) return;
    const templateId = template.id;
    const request =
      transcriptId !== null ? api.createSummary(transcriptId, templateId) : api.createSampleSummary?.(templateId);
    if (!request) return;
    setWorking((current) => ({ ...current, [templateId]: 'generating' }));
    request
      .then((summary) => {
        if (!alive.current) return;
        setSummaries((current) => ({ ...current, [templateId]: summary }));
        setWorking((current) => {
          const rest = { ...current };
          delete rest[templateId];
          return rest;
        });
      })
      .catch(() => {
        if (alive.current) setWorking((current) => ({ ...current, [templateId]: 'failed' }));
      });
  }, [api, transcriptId, template]);

  const previewTemplate = useMemo(
    () => (api.previewTemplate ? (structure: TemplateBlock[]) => api.previewTemplate!(structure, transcriptId) : null),
    [api, transcriptId],
  );

  return {
    templates,
    template,
    selectTemplate,
    deleteTemplate,
    saveTemplate,
    summary: template ? (summaries[template.id] ?? null) : null,
    status: (template && working[template.id]) || 'idle',
    canGenerate,
    previewTemplate,
    generate,
  };
}
