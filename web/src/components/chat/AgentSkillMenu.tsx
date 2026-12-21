import { memo, useMemo, useSyncExternalStore, type ComponentProps, type ReactNode } from 'react';
import {
  PromptInputAdaptiveTextarea, PromptInputMenu, PromptInputMenuAnchor, PromptInputMenuContent, PromptInputMenuEmpty,
  PromptInputMenuGroup, PromptInputMenuItem, PromptInputMenuItemDescription, PromptInputMenuItemLabel, usePromptInputMenu,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { ComposerDraft } from '../../hooks/composerDraft';
import { matchSkills, splitSkill, type AgentSkill } from '../../hooks/useAgentSkills';
import type { SkillPicker } from '../../hooks/useSkillPicker';

const SkillOption = memo(function SkillOption({ skill, onPick }: { skill: AgentSkill; onPick: (command: string) => void }) {
  return (
    <PromptInputMenuItem value={skill.command} onSelect={() => onPick(skill.command)}>
      {/* The name: a plugin UUID in the command would only crowd out the description; the section names the plugin. */}
      <PromptInputMenuItemLabel>/{skill.name}</PromptInputMenuItemLabel>
      <PromptInputMenuItemDescription>{skill.description}</PromptInputMenuItemDescription>
    </PromptInputMenuItem>
  );
});

/** Sections by source: Atlas's own first, then one per plugin by name. */
function groupSkills(skills: readonly AgentSkill[]): { key: string; platform: boolean; name: string; skills: AgentSkill[] }[] {
  const groups = new Map<string, { key: string; platform: boolean; name: string; skills: AgentSkill[] }>();
  for (const s of skills) {
    const key = s.platform ? '' : s.plugin_id;
    let g = groups.get(key);
    if (!g) groups.set(key, g = { key, platform: s.platform, name: s.plugin_name, skills: [] });
    g.skills.push(s);
  }
  return [...groups.values()].sort((a, b) => Number(b.platform) - Number(a.platform) || a.name.localeCompare(b.name));
}

/** The list behind the composer; `children` is the composer. */
export function AgentSkillMenu({ picker, children }: { picker: SkillPicker; children: ReactNode }) {
  const { t } = useTheme();
  const { open, onOpenChange, state, query, pick } = picker;
  const groups = useMemo(() => (state.skills ? groupSkills(matchSkills(state.skills, query)) : []), [state, query]);
  return (
    <PromptInputMenu open={open} onOpenChange={onOpenChange}>
      <PromptInputMenuContent label={t('agentSkills')}>
        {state.skills ? <>
          {groups.map(g => (
            <PromptInputMenuGroup key={g.key} heading={g.platform ? t('agentSkillsPlatform') : t('agentSkillsPlugin').replace('{name}', g.name)}>
              {g.skills.map(s => <SkillOption key={s.command} skill={s} onPick={pick} />)}
            </PromptInputMenuGroup>
          ))}
          <PromptInputMenuEmpty>{state.skills.length ? t('agentSkillsNoMatch').replace('{query}', query) : t('agentSkillsNone')}</PromptInputMenuEmpty>
        </> : state.status === 'failed' ? <PromptInputMenuEmpty>{t('agentSkillsFailed')}</PromptInputMenuEmpty>
          : <PromptInputMenuEmpty aria-busy="true">{t('loading')}</PromptInputMenuEmpty>}
      </PromptInputMenuContent>
      <PromptInputMenuAnchor>{children}</PromptInputMenuAnchor>
    </PromptInputMenu>
  );
}

/**
 * The composer's text field inside AgentSkillMenu: shows the draft without
 * the chosen skill's prefix and drives the list while it is open; Backspace
 * at the start removes the chip.
 */
export function SkillMenuTextarea({ draft, picker, ...props }: { draft: ComposerDraft; picker: SkillPicker }
  & Omit<ComponentProps<typeof PromptInputAdaptiveTextarea>, 'value' | 'onChange'>) {
  const menu = usePromptInputMenu();
  const text = useSyncExternalStore(draft.subscribe, draft.get);
  const { chip, remove } = picker;
  const { prefix, rest } = splitSkill(text, chip);
  return <PromptInputAdaptiveTextarea {...props} value={rest} onChange={event => draft.set(prefix + event.target.value)}
    onKeyDown={event => {
      if (menu.onKeyDown(event)) return;
      const composing = event.nativeEvent.isComposing || event.keyCode === 229;
      // While the list is still read, ↵ waits for it instead of sending a half-typed command.
      if (picker.open && picker.state.status === 'loading' && event.key === 'Enter' && !event.shiftKey && !composing) {
        event.preventDefault();
        return;
      }
      const field = event.currentTarget;
      if (chip && !composing && event.key === 'Backspace' && field.selectionStart === 0 && field.selectionEnd === 0) {
        event.preventDefault();
        remove();
      }
    }} {...menu.inputProps} />;
}
