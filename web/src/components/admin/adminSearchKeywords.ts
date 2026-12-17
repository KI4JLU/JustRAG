import type { AdminSection } from '../../hooks/adminDialog';
import { RIGHT_LABEL_KEY } from '../../utils/kbRoleRights';
import { GLOSSARY_RIGHT_LABEL_KEY } from '../../utils/glossaryRoleRights';
import { MCP_BUILTIN_LABELS } from './mcpServers';
import { AGENT_SEARCH_KEYS } from './agentSections';
import { AGENT_TOOL_KEYS } from './agentSettings';

/*
 * What the admin dialog's search matches besides a section's name: the labels of the fields,
 * groups and columns inside it, so „Top-K", „Google" or „Impressum" find the section that
 * holds them. Translation keys (read in the session language) plus a few fixed words.
 * settingsSearchKeywords.test.ts fails when a settings row's label is missing here.
 */
export const ADMIN_SEARCH_KEYS: Record<AdminSection, readonly string[]> = {
    configs: [
        'provider', 'configName', 'chatModels', 'embeddingModels', 'rerankModels', 'ttsModels', 'sttModels',
        'modelsPerJob', 'modelTierFast', 'cragGraderModel', 'kgExtractionModel', 'contextualEnrichmentModel',
        'chatPlanExecuteModel', 'chatPlanExecuteDAGIterativeModel', 'chatLongmemExtractionModel', 'chatSelfRAGModel', 'raptorSummaryModel',
        'apiKey', 'baseUrl', 'reasoning',
    ],
    auth: [
        'authProviders', 'providerName', 'providerType', 'ldapUrl', 'bindDn', 'bindCredentials', 'searchBaseDn', 'ldapUniqueIdAttribute',
        'oidcIssuerUrl', 'oidcClientId', 'oidcClientSecret', 'oidcRedirectUri', 'oidcScopes', 'oidcSuccessRedirect', 'oidcPostLogoutRedirect',
        'luLocalLogin',
    ],
    search: [
        'webSearchSection', 'googleSearchApiKey', 'googleSearchCx',
        'webSearchEnabled',
    ],
    agents: [
        'adminTabAgents', 'adminAtlasAgent', 'admAgentChat', 'admAgentGate', 'admAgentApproval',
        'asstName', 'asstDescription', 'admAgentModel', 'admAgentTools', ...AGENT_TOOL_KEYS,
        'plugins', 'pluginAdd', 'pluginUpload', 'pluginUploadVersion', 'pluginUploaded', 'pluginSources', 'pluginSource', 'pluginAvailability', 'pluginOverview', 'pluginRepo', 'pluginBranch', 'pluginSync', 'pluginEnabled',
        'pluginCredentials', 'pluginGitUsername', 'pluginGitToken', 'pluginClearGitToken', 'pluginAutomaticSync', 'pluginSchedule', 'pluginAutoActivate',
        'pluginManual', 'pluginNightly', 'pluginWebhook', 'pluginWebhookUrl', 'pluginWebhookSecret', 'pluginWebhookRotate',
        'pluginWebhookDisable', 'pluginWebhookEnable', 'pluginLastSync', 'pluginNeedsReview',
        'pluginLive', 'pluginNewest', 'pluginLastUpload', 'pluginLiveVersion', 'pluginNewestVersion', 'pluginDraft', 'pluginReview', 'pluginHistory', 'pluginSkills', 'pluginAgents',
        'pluginConnectors', 'pluginContent', 'pluginPolicy', 'pluginToken', 'pluginClear', 'pluginDelete', 'enabled',
        'admAgentSteps', 'admAgentUnlimited', 'admAgentAvailability', 'admAgentAll', 'admAgentAdmins', 'admAgentRestore',
    ],
    mcp: ['admMcpTitle', 'admMcpUseRegistry', ...Object.values(MCP_BUILTIN_LABELS), 'admMcpInternal', 'admMcpExternal',
        'admMcpAddServer', 'admMcpName', 'admMcpUrl', 'admMcpAuth', 'admMcpToken', 'admMcpBearer',
        'admMcpServersLabel', 'admMcpCheck'],
    agent: [...AGENT_SEARCH_KEYS],
    'tech-reports': ['techReportsTitle', 'techKind', 'techModel', 'techStatus', 'techPeriod', 'techNote', 'techIssue'],
    approvals: ['apprOpen', 'apprDecided', 'apprAccept', 'apprDecline', 'apprRequestReview', 'apprKeywords'],
    site: [
        'namesSection', 'institutionNameLabel', 'systemNameLabel', 'assistantNameLabel',
        'confluenceSettings', 'confluenceEnabled', 'confluenceBaseUrl', 'gitRepoSettings', 'gitRepoEnabled',
        'policyAcceptanceSection', 'policyAcceptanceVersion', 'policyAcceptanceChangeNote',
    ],
    extensions: ['extensionTranslation', 'translatorEnabled', 'translatorModel'],
    notice: [
        'systemNoticeEnabled', 'systemNoticeEdit', 'systemNoticeTone', 'systemNoticePlacement', 'systemNoticeTitle',
        'systemNoticeTemplate', 'systemNoticeText', 'systemNoticeLink', 'systemNoticeLinkUrl', 'systemNoticeLinkLabel',
        'systemNoticeDismissible', 'systemNoticePreview', 'systemNoticeTemplateName',
    ],
    'kb-overview': [
        'kbColTopic', 'colOwner', 'kbColStatus', 'kbListColSources', 'colSize', 'kbColUsage', 'kbColLastActive', 'kbMetricsToggle',
        'kbFilterShared', 'kbFilterGlobal', 'kbFilterProblems', 'colChats', 'colCreated', 'colOldestContent', 'colStaleShare',
        'colLastSync', 'colRagas',
    ],
    'global-kbs': ['unpublishKb'],
    templates: ['tplTabRoles', 'categories', 'tplDefault', 'asstPrompt', 'asstName', 'asstDescription', 'tplColor', 'asstRolePromptLayer', 'tplEnabled', 'categoryColor'],
    users: [
        'adminUsersSearch', 'adminUsersFilterRole', 'userInfo', 'roleUser', 'roleApiUser', 'roleAdmin',
        'roleSuperAdmin', 'deleteUser', 'firstName', 'lastName', 'username', 'role', 'userInfoMemberSince', 'userInfoId',
        'emailAddress', 'luAddUser', 'luSetupLink', 'luResetLink', 'luLinkField', 'luDisable', 'luEnable',
        'luLoginMethod', 'luStatus', 'luOpenLink', 'luSendInvite',
    ],
    roles: [
        'arSystemRolesTitle', 'arKbRolesTitle', 'arGlossaryRolesTitle', 'arMappingTitle', 'arPerTopic',
        'roleUser', 'roleApiUser', 'roleAdmin', 'roleSuperAdmin', 'kbRoleOwner', 'kbRoleAdmin', 'kbRoleEdit', 'kbRoleView',
        // The per-topic rights matrix (read-only here): its row labels.
        ...Object.values(RIGHT_LABEL_KEY),
        // The extension rights and the glossary rights, likewise.
        'arGroupExtensions', 'arRightUseTranslation', ...Object.values(GLOSSARY_RIGHT_LABEL_KEY),
    ],
    health: ['reembedAllTitle'],
    eval: [
        'evalRunner', 'evalGoldenSets', 'evalGenerateTitle', 'evalGoldenSet', 'evalCompare', 'evalDuration', 'evalHistory',
        'evalGenLookup', 'evalGenComplex', 'evalGenEnumeration', 'evalGenMultiHop', 'evalLabel', 'evalKbId', 'evalTopK', 'evalJudge',
    ],
};

/**
 * Words that are not translated: protocol names, queue names, the web/API pair — and the old
 * names of what the admin now reads as „Thema"/„Quelle" (topic/source), so an admin who still
 * searches for „KB", „Knowledge Base" or „Dateien" finds the section.
 */
const OLD_TOPIC_WORDS = ['KB', 'Knowledge Base', 'Wissensdatenbank', 'Wissensbasis', 'Wissensbank'] as const;
const FIXED_WORDS: Partial<Record<AdminSection, readonly string[]>> = {
    auth: ['LDAP', 'OIDC'],
    agents: ['agent_chat_enabled', 'agent_chat_allow_chat_approval', 'agent_plugin_allowed_sources', 'max_steps'],
    'kb-overview': ['Web', 'API', ...OLD_TOPIC_WORDS, 'Dateien', 'Files'],
    'global-kbs': [...OLD_TOPIC_WORDS],
    mcp: ['mcp_servers', 'chat_use_mcp_tools', 'chat_code_exec_enabled', ...Object.keys(MCP_BUILTIN_LABELS)],
    agent: ['KB-Router', 'KB router'],
    health: ['System Health', 'Queue', 'Redis', 'CPU', 'Knowledge Bases', 'Dateien', 'Files'],
};

/** Called for each visible section when building the dialog's navigation and search. */
export function adminSectionKeywords(section: AdminSection, t: (key: string) => string): string[] {
    return [...ADMIN_SEARCH_KEYS[section].map(t), ...(FIXED_WORDS[section] ?? [])];
}
