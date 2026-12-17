export type ToolLevel = 'allow' | 'ask_chat' | 'ask' | 'block';

/** Label keys of the built-in agent tools; an unknown tool shows its name. */
export const TOOL_LABELS: Readonly<Record<string, string>> = {
    kb_search: 'admAgentTool_kb_search', load_skill: 'admAgentTool_load_skill', Read: 'admAgentTool_Read', Glob: 'admAgentTool_Glob',
    Grep: 'admAgentTool_Grep', memory_read: 'admAgentTool_memory_read',
    memory_write: 'admAgentTool_memory_write', web_search: 'admAgentTool_web_search', web_fetch: 'admAgentTool_web_fetch',
    TodoWrite: 'admAgentTool_TodoWrite', Write: 'admAgentTool_Write', Edit: 'admAgentTool_Edit', Bash: 'admAgentTool_Bash', SendUserFile: 'admAgentTool_SendUserFile', Agent: 'admAgentTool_Agent', code_exec: 'admAgentTool_code_exec',
    AskUserQuestion: 'admAgentTool_AskUserQuestion',
};
export const TOOL_GROUPS = [['read', 'admAgentToolsRead'], ['act', 'admAgentToolsAct']] as const;
/** The labels of the tool and web sections, for the admin dialog search. */
export const AGENT_TOOL_KEYS = [
    ...TOOL_GROUPS.map(([, key]) => key), ...Object.values(TOOL_LABELS), 'admAgentWeb',
    'admAgentSearchUses', 'admAgentFetchUses', 'admAgentDomainMode', 'admAgentDomains', 'admAgentCity', 'admAgentRegion', 'admAgentCountry',
];
export const TOOL_LEVELS: readonly ToolLevel[] = ['allow', 'ask_chat', 'ask', 'block'];

export interface WebOptions {
    search_max_uses: number;
    fetch_max_uses: number;
    allowed_domains: string[];
    blocked_domains: string[];
    location: { city: string; region: string; country: string };
}

export interface AgentSettings {
    name: string;
    description: string;
    max_steps: number | null;
    availability: 'all' | 'admins' | 'off';
    /** Effective level per listed tool. Older servers send neither field. */
    tools?: Record<string, ToolLevel>;
    web?: WebOptions;
}

/** One row of the tool list: whether the model can get the tool, and why not. */
export interface ToolStatus {
    name: string;
    group: 'read' | 'act';
    level: ToolLevel;
    default: ToolLevel;
    /** The levels the tool can be set to; absent: all. */
    levels?: ToolLevel[];
    available: boolean;
    reason?: 'blocked' | 'web_search_disabled' | 'web_search_not_configured' | 'web_options_invalid' | 'sandbox_unavailable' | 'not_available';
    condition?: 'needs_topic' | 'needs_session_memory' | 'needs_skills';
}

export interface AdminAgent {
    id: string;
    settings: AgentSettings;
    defaults: AgentSettings;
    model: string;
    tools: string[];
    tool_status?: ToolStatus[];
    /** The stored web options are unreadable: web tools are off until saved again. */
    web_invalid?: boolean;
    code_exec_available: boolean;
    kb_tools_available: boolean;
}

export type DomainMode = 'none' | 'allow' | 'block';

/** The web options as typed: numbers and the domain list stay text until Save. */
export interface WebDraft {
    search_max_uses: string;
    fetch_max_uses: string;
    domain_mode: DomainMode;
    domains: string;
    city: string;
    region: string;
    country: string;
    /** Edited in the form: a touched web section is saved even with unchanged values (the repair of unreadable stored options). */
    touched: boolean;
}

// Keep the typed step limit as text until Save, including an empty field or an invalid edit.
export type AgentDraft = Omit<AgentSettings, 'max_steps' | 'tools' | 'web'> & {
    max_steps: string;
    tools: Record<string, ToolLevel>;
    web: WebDraft | null;
};

function webDraft(web: WebOptions | undefined): WebDraft | null {
    if (!web) return null;
    const mode: DomainMode = web.allowed_domains.length ? 'allow' : web.blocked_domains.length ? 'block' : 'none';
    return {
        search_max_uses: String(web.search_max_uses), fetch_max_uses: String(web.fetch_max_uses), domain_mode: mode,
        domains: (mode === 'allow' ? web.allowed_domains : web.blocked_domains).join('\n'),
        city: web.location.city, region: web.location.region, country: web.location.country, touched: false,
    };
}

export function agentDraft(settings: AgentSettings): AgentDraft {
    return { ...settings, max_steps: settings.max_steps?.toString() ?? '', tools: { ...settings.tools }, web: webDraft(settings.web) };
}

/** The domains of a draft as the server stores them: one per line, trimmed, no blanks. */
export const draftDomains = (text: string) => text.split(/[\n,]/).map(d => trimSetting(d).toLowerCase()).filter(Boolean);

export function webPayload(web: WebDraft): WebOptions {
    const domains = web.domain_mode === 'none' ? [] : draftDomains(web.domains);
    return {
        search_max_uses: Number(web.search_max_uses), fetch_max_uses: Number(web.fetch_max_uses),
        allowed_domains: web.domain_mode === 'allow' ? domains : [],
        blocked_domains: web.domain_mode === 'block' ? domains : [],
        location: { city: trimSetting(web.city), region: trimSetting(web.region), country: trimSetting(web.country).toUpperCase() },
    };
}

const sameWeb = (a: WebDraft | null, b: WebDraft | null) => a === b || (!!a && !!b
    && (Object.keys(a) as (keyof WebDraft)[]).every(key => a[key] === b[key]));

export function sameDraft(a: AgentDraft, b: AgentDraft) {
    return a.name === b.name && a.description === b.description && a.max_steps === b.max_steps
        && a.availability === b.availability && sameWeb(a.web, b.web)
        && Object.keys({ ...a.tools, ...b.tools }).every(name => a.tools[name] === b.tools[name]);
}

export function validUses(value: string) {
    return /^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 20;
}

// Mirrors the server's domainPattern: a DNS host name of two or more labels.
const DOMAIN_RE = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** A domain list for "only these" / "all except these": 1 to 50 host names. */
export function validDomains(text: string) {
    const list = draftDomains(text);
    return list.length >= 1 && list.length <= 50 && list.every(d => d.length <= 253 && DOMAIN_RE.test(d.replace(/\.$/, '')));
}

export const validCountry = (value: string) => /^[A-Za-z]{2}$/.test(trimSetting(value)) || trimSetting(value) === '';

export const validPlace = (value: string) => !value.includes('\0') && Array.from(trimSetting(value)).length <= 100;

/** Whether the web part of a draft differs from what the server sent. */
export const webChanged = (draft: WebDraft | null, saved: WebOptions | undefined) => !sameWeb(draft, webDraft(saved));

// Match strings.TrimSpace and utf8.RuneCountInString in the admin API.
export const trimSetting = (text: string) => text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '');

export function validAgentText(text: string, min: number, max: number) {
    const length = Array.from(trimSetting(text)).length;
    return !text.includes('\0') && length >= min && length <= max;
}

export function validStepLimit(value: string) {
    return value === '' || (/^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 1000);
}
