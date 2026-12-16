import { useCallback, useEffect, useRef, useState } from 'react';
import { draftInput, type TemplateDraft } from './templateDraft';
import type { Summary, Template, TranscriptionApi } from './types';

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
  /** (Re)writes the summary of the chosen template. */
  generate: () => void;
}

/**
 * The summary of one finished transcript (all its files): the templates to choose from, the chosen one (remembered in the
 * browser) and the summaries written so far, one per template. Without a transcript (`null`, the Export tab's
 * example) the templates work as ever and nothing is written. It lives in the result view, so it
 * stays when the tab changes.
 */
export function useSummary(api: TranscriptionApi, transcriptId: string | null): SummaryController {
  const [templates, setTemplates] = useState<SummaryController['templates']>({ status: 'loading', list: [] });
  const [chosen, setChosen] = useState<string | null>(readStoredTemplate);
  const [summaries, setSummaries] = useState<Record<string, Summary>>({});
  const [working, setWorking] = useState<{ templateId: string; failed: boolean } | null>(null);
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

  const generate = useCallback(() => {
    // No transcript of the user's (the Export tab's example): the server has nothing to summarise.
    if (!template || transcriptId === null) return;
    const templateId = template.id;
    setWorking({ templateId, failed: false });
    api
      .createSummary(transcriptId, templateId)
      .then((summary) => {
        if (!alive.current) return;
        setSummaries((current) => ({ ...current, [templateId]: summary }));
        setWorking(null);
      })
      .catch(() => {
        if (alive.current) setWorking({ templateId, failed: true });
      });
  }, [api, transcriptId, template]);

  const here = working?.templateId === template?.id ? working : null;
  return {
    templates,
    template,
    selectTemplate,
    deleteTemplate,
    saveTemplate,
    summary: template ? (summaries[template.id] ?? null) : null,
    status: here === null ? 'idle' : here.failed ? 'failed' : 'generating',
    generate,
  };
}
