import { useLayoutEffect, useRef, useState, useSyncExternalStore, type ComponentProps } from 'react';
import { ArrowUp, Loader2, WandSparkles } from 'lucide-react';
import {
  PromptInputAdaptiveTextarea, PromptInputSubmit, PromptInputActionMenu,
  PromptInputActionMenuTrigger, PromptInputActionMenuContent, PromptInputActionMenuItem,
} from '@ki4jlu/design-system';
import type { ComposerDraft } from '../../hooks/composerDraft';
import { API_BASE_URL, authFetch } from '../../api';
import { useKbChat } from '../../contexts/KbChatContext';
import { useKbCore } from '../../contexts/KbCoreContext';
import { useTheme } from '../../contexts/ThemeContext';

/** Only this leaf needs the full text on every keystroke. */
export function ComposerTextarea({ draft, ...props }: { draft: ComposerDraft } & Omit<ComponentProps<typeof PromptInputAdaptiveTextarea>, 'value' | 'onChange'>) {
  const text = useSyncExternalStore(draft.subscribe, draft.get);
  return <PromptInputAdaptiveTextarea {...props} value={text} onChange={event => draft.set(event.target.value)} />;
}

export function DraftTextarea({ placeholder, notch }: { placeholder: string; notch: { left: number; right: number } }) {
  const { chat: { draft, textareaRef } } = useKbChat();
  return (
    <ComposerTextarea
      draft={draft}
      id="chat-message-input"
      ref={textareaRef}
      aria-label={placeholder}
      className="px-4 text-base leading-normal"
      enterKeyHint="send"
      placeholder={placeholder}
      rows={1}
      inlineLeft={notch.left}
      inlineRight={notch.right}
      laneHeight={48}
      maxHeight={240}
    />
  );
}

export function EnhanceDraftMenu() {
  const { chat: { draft, textareaRef, activeChatId, transcriptKey } } = useKbChat();
  const { currentKb } = useKbCore();
  const { t, language } = useTheme();
  const hasText = useSyncExternalStore(draft.subscribe, draft.hasText);
  const [enhancing, setEnhancing] = useState<'rewrite' | 'expand' | 'spell' | null>(null);
  const kbId = currentKb?.id;
  const composer = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    const controller = new AbortController();
    composer.current = controller;
    return () => controller.abort();
  }, [draft, activeChatId, kbId, transcriptKey]);

  const handleEnhanceDraft = async (mode: 'rewrite' | 'expand' | 'spell') => {
    const signal = composer.current?.signal;
    const revision = draft.getRevision();
    const query = draft.get().trim();
    if (!query || enhancing || !signal || signal.aborted) return;
    setEnhancing(mode);
    try {
      const res = await authFetch(`${API_BASE_URL}/api/enhance`, {
        method: 'POST',
        signal,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ query, type: mode, kbId, language }),
      });
      if (!res.ok) throw new Error(`enhance failed: ${res.status}`);
      const data = await res.json() as { enhanced?: string };
      const enhanced = data.enhanced?.trim();
      if (!enhanced || signal.aborted || revision !== draft.getRevision()) return;
      draft.set(enhanced);
      textareaRef.current?.focus();
    } catch (err) {
      if (!signal.aborted) console.error('Draft enhancement failed:', err);
    } finally {
      setEnhancing(null);
    }
  };

  return (
    <PromptInputActionMenu>
      <PromptInputActionMenuTrigger
        id="chat-composer-enhance-trigger"
        disabled={!hasText || enhancing !== null}
        title={hasText ? t('enhanceTooltip') : t('enhanceNeedsDraft')}
        aria-label={t('enhanceTooltip')}
        aria-busy={enhancing !== null || undefined}
      >
        {enhancing
          ? <Loader2 className="animate-spin" aria-hidden="true" />
          : <WandSparkles aria-hidden="true" />}
      </PromptInputActionMenuTrigger>
      <PromptInputActionMenuContent id="chat-composer-enhance-menu" align="end">
        {(['rewrite', 'expand', 'spell'] as const).map(m => (
          <PromptInputActionMenuItem
            key={m}
            id={`chat-composer-enhance-${m}`}
            onSelect={() => { void handleEnhanceDraft(m); }}
          >
            {m === 'rewrite' ? t('rewrite') : m === 'expand' ? t('expand') : t('spell')}
          </PromptInputActionMenuItem>
        ))}
      </PromptInputActionMenuContent>
    </PromptInputActionMenu>
  );
}

export function DraftSubmit({ canSend }: { canSend: boolean }) {
  const { chat: { draft, loading, canStopTurn, stoppingTurn, stopTurn } } = useKbChat();
  const { t } = useTheme();
  const hasText = useSyncExternalStore(draft.subscribe, draft.hasText);
  if (canStopTurn) {
    return (
      <PromptInputSubmit
        id="chat-composer-submit"
        className="size-10"
        type="button"
        status="streaming"
        disabled={stoppingTurn}
        aria-label={t(stoppingTurn ? 'chatTurnStopping' : 'chatTurnStop')}
        onClick={stopTurn}
      />
    );
  }
  return (
    <PromptInputSubmit
      id="chat-composer-submit"
      className="size-10"
      status={loading ? 'submitted' : undefined}
      disabled={loading || !canSend || !hasText}
      aria-label={t('sendMessage')}
    >
      <ArrowUp aria-hidden="true" />
    </PromptInputSubmit>
  );
}
