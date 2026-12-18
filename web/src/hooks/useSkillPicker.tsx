import { useCallback, useMemo, useRef, useState, useSyncExternalStore, type RefObject } from 'react';
import { SquareSlash } from 'lucide-react';
import { Kbd, PromptInputActionMenuItem, PromptInputChip } from '@ki4jlu/design-system';
import { useTheme } from '../contexts/ThemeContext';
import type { ComposerDraft } from './composerDraft';
import { chipCommand, slashQuery, splitSkill, useAgentSkills } from './useAgentSkills';

/**
 * The agent composer's skill picker. The chosen skill lives in the draft as
 * its leading `/<command> ` — the form the server loads before the answer —
 * and shows as a chip in the attachment row, not as text.
 */
export function useSkillPicker(agentId: string, draft: ComposerDraft, disabled: boolean, textareaRef: RefObject<HTMLTextAreaElement | null>) {
  const { t } = useTheme();
  // Only what the picker needs, so a keystroke in the text re-renders nothing here.
  const prefix = useSyncExternalStore(draft.subscribe, () => chipCommand(draft.get()));
  const typed = useSyncExternalStore(draft.subscribe, () => slashQuery(splitSkill(draft.get(), null).rest));
  const [dismissed, setDismissed] = useState(false);
  const [forced, setForced] = useState(false);
  // Esc keeps it closed until the slash word is gone.
  if (dismissed && typed === null) setDismissed(false);
  const open = !disabled && (forced || (typed !== null && !dismissed));
  const state = useAgentSkills(agentId, open, prefix !== null);
  const known = useMemo(() => new Set(state.skills?.map(s => s.command)), [state]);
  const chip = prefix !== null && known.has(prefix) ? prefix : null;
  const query = typed ?? '';

  const focus = useCallback(() => setTimeout(() => textareaRef.current?.focus(), 0), [textareaRef]);
  const pick = useCallback((command: string) => {
    const { rest } = splitSkill(draft.get(), chip);
    // Only the slash word typed to search is replaced; text written before „+" › Skills stays.
    draft.set(`/${command} ${typed !== null && !forced ? '' : rest}`);
    setForced(false);
    focus();
  }, [draft, chip, typed, forced, focus]);
  const remove = useCallback(() => {
    draft.set(splitSkill(draft.get(), chip).rest);
    focus();
  }, [draft, chip, focus]);
  const onOpenChange = useCallback((next: boolean) => {
    if (!next) { setDismissed(true); setForced(false); }
  }, []);

  const chipNode = chip && <PromptInputChip icon={<SquareSlash />} label={chip}
    removeLabel={t('agentSkillRemove').replace('{name}', chip)} onRemove={remove} />;
  // „+" › Skills: the same list, whatever is typed already.
  // The + menu hands the focus back to its trigger as it closes; after „Skills" the text takes it.
  const toText = useRef(false);
  const onMenuCloseAutoFocus = useCallback((event: Event) => {
    if (!toText.current) return;
    toText.current = false;
    event.preventDefault();
    textareaRef.current?.focus();
  }, [textareaRef]);
  const menuItem = <PromptInputActionMenuItem disabled={disabled} onSelect={() => { setDismissed(false); setForced(true); toText.current = true; }}>
    <SquareSlash className="mr-2 size-4" aria-hidden="true" />
    <span className="flex-1">{t('agentSkills')}</span>
    <Kbd>/</Kbd>
  </PromptInputActionMenuItem>;
  return { open, onOpenChange, state, query, chip, pick, remove, chipNode, menuItem, onMenuCloseAutoFocus };
}

export type SkillPicker = ReturnType<typeof useSkillPicker>;
