import { useCallback, useEffect, useRef, useState } from 'react';
import { DEFAULT_FORMAT, PRESETS, presetOf, readFormat, type PresetId, type TranscriptFormat } from './transcriptFormat';
import type { SavedFormat, TranscriptionApi } from './types';

const STORAGE_KEY = 'transcriptionFormat';

function readStored(): TranscriptFormat {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    return raw ? readFormat(JSON.parse(raw)) : DEFAULT_FORMAT;
  } catch {
    // A private window, blocked storage or a broken value: the default layout.
    return DEFAULT_FORMAT;
  }
}

function store(format: TranscriptFormat): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(format));
  } catch {
    // Not remembered; nothing else depends on it.
  }
}

export interface FormatController {
  format: TranscriptFormat;
  /** The preset the format is, or `null` (a changed one: „Benutzerdefiniert“, or one of the user's own). */
  preset: PresetId | null;
  /** The user's own layout in use, if the format is one and unchanged. */
  own: SavedFormat | null;
  setFormat: (change: Partial<TranscriptFormat>) => void;
  choosePreset: (id: PresetId) => void;
  chooseOwn: (format: SavedFormat) => void;
  /** The user's own layouts; `available` false while the server cannot keep them. */
  saved: { available: boolean; list: readonly SavedFormat[] };
  /** Saves the format under a name (a name taken gets „ (1)“, as ki-chat); `null` when the server would not. */
  save: (name: string) => Promise<SavedFormat | null>;
  remove: (id: string) => Promise<boolean>;
}

const sameSwitches = (format: TranscriptFormat, own: SavedFormat): boolean =>
  format.hidden.length === 0 &&
  (['speakers', 'timestamps', 'avatars', 'bubbles', 'anonymize', 'order'] as const).every((key) => format[key] === own[key]);

/**
 * The layout of the full transcript (ki-chat's „Formatierung“): remembered in the browser, so it holds
 * for every later transcript; the user's own layouts from the server where it keeps them.
 */
export function useTranscriptFormat(api: TranscriptionApi): FormatController {
  const [format, setState] = useState<TranscriptFormat>(readStored);
  const [ownId, setOwnId] = useState<string | null>(null);
  const [list, setList] = useState<SavedFormat[]>([]);
  const alive = useRef(true);
  const available = api.listFormats !== undefined && api.saveFormat !== undefined;

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  useEffect(() => {
    if (!api.listFormats) return;
    const controller = new AbortController();
    api
      .listFormats(controller.signal)
      .then((formats) => {
        if (!controller.signal.aborted) setList(formats);
      })
      .catch(() => {
        // No own layouts to show; the presets still work.
      });
    return () => controller.abort();
  }, [api]);

  const apply = useCallback((next: TranscriptFormat) => {
    setState(next);
    store(next);
  }, []);

  const setFormat = useCallback(
    (change: Partial<TranscriptFormat>) => {
      setState((current) => {
        const next = { ...current, ...change };
        store(next);
        return next;
      });
    },
    [],
  );

  const choosePreset = useCallback((id: PresetId) => {
    setOwnId(null);
    apply({ ...PRESETS[id], hidden: [] });
  }, [apply]);

  const chooseOwn = useCallback((own: SavedFormat) => {
    setOwnId(own.id);
    apply({
      speakers: own.speakers,
      timestamps: own.timestamps,
      avatars: own.avatars,
      bubbles: own.bubbles,
      anonymize: own.anonymize,
      order: own.order,
      hidden: [],
    });
  }, [apply]);

  const save = useCallback(
    async (name: string): Promise<SavedFormat | null> => {
      if (!api.saveFormat) return null;
      const base = name.trim();
      if (!base) return null;
      // As ki-chat: a name taken (any case) gets „ (1)“, „ (2)“ …
      let finalName = base;
      for (let n = 1; list.some((one) => one.name.toLowerCase() === finalName.toLowerCase()); n += 1) finalName = `${base} (${n})`;
      const { speakers, timestamps, avatars, bubbles, anonymize, order } = format;
      try {
        const saved = await api.saveFormat({ speakers, timestamps, avatars, bubbles, anonymize, order, name: finalName });
        if (alive.current) {
          setList((current) => [...current.filter((one) => one.id !== saved.id), saved]);
          setOwnId(saved.id);
        }
        return saved;
      } catch {
        return null;
      }
    },
    [api, format, list],
  );

  const remove = useCallback(
    async (id: string): Promise<boolean> => {
      if (!api.deleteFormat) return false;
      try {
        await api.deleteFormat(id);
      } catch {
        return false;
      }
      if (alive.current) {
        setList((current) => current.filter((one) => one.id !== id));
        setOwnId((current) => (current === id ? null : current));
      }
      return true;
    },
    [api],
  );

  const ownCandidate = list.find((one) => one.id === ownId) ?? null;
  const own = ownCandidate && sameSwitches(format, ownCandidate) ? ownCandidate : null;
  return {
    format,
    preset: own ? null : presetOf(format),
    own,
    setFormat,
    choosePreset,
    chooseOwn,
    saved: { available, list },
    save,
    remove,
  };
}
