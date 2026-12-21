export interface AgentSettings {
    name: string;
    description: string;
    max_steps: number | null;
    availability: 'all' | 'admins' | 'off';
}

export interface AdminAgent {
    id: string;
    settings: AgentSettings;
    defaults: AgentSettings;
    model: string;
    tools: string[];
    code_exec_available: boolean;
    kb_tools_available: boolean;
}

// Keep the typed step limit as text until Save, including an empty field or an invalid edit.
export type AgentDraft = Omit<AgentSettings, 'max_steps'> & { max_steps: string };

export function agentDraft(settings: AgentSettings): AgentDraft {
    return { ...settings, max_steps: settings.max_steps?.toString() ?? '' };
}

export function sameDraft(a: AgentDraft, b: AgentDraft) {
    return a.name === b.name && a.description === b.description && a.max_steps === b.max_steps
        && a.availability === b.availability;
}

// Match strings.TrimSpace and utf8.RuneCountInString in the admin API.
export const trimSetting = (text: string) => text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '');

export function validAgentText(text: string, min: number, max: number) {
    const length = Array.from(trimSetting(text)).length;
    return !text.includes('\0') && length >= min && length <= max;
}

export function validStepLimit(value: string) {
    return value === '' || (/^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 1000);
}
