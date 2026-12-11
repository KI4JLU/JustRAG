import type { SettingsTab } from './UserSettingsModal';

/*
 * What the user settings search matches besides a section's name: the labels inside it.
 * Translation keys (read in the session language) plus a few fixed words.
 * settingsSearchKeywords.test.ts fails when a settings row's label is missing here.
 */
export const USER_SETTINGS_SEARCH_KEYS: Record<SettingsTab, readonly string[]> = {
    general: ['appearance', 'contrast', 'accentColor', 'colorsLabel', 'languageLabel'],
    chat: ['promptSuggestions', 'followUpsLabel', 'autoScrollLabel', 'chatWidthLabel'],
    profile: ['username', 'firstName', 'lastName', 'emailAddress', 'role', 'pwRowLabel', 'pwChange', 'pwCurrent', 'spNewPassword', 'spRepeatPassword'],
    connectors: ['apiKeys', 'confluenceProfileTitle'],
    // The per-type labels come from TYPE_PREF_LABEL_KEYS (built at runtime, so listed here by hand).
    notifications: [
        'notifPrefKbUpdated', 'notifPrefSourceUpdated', 'notifPrefKbShared', 'notifPrefKbRoleChanged', 'notifPrefKbRemoved', 'notifPrefChatShared',
        'notifPrefIngestCompleted', 'notifPrefIngestFailed', 'notifPrefResearchCompleted', 'notifPrefResearchFailed', 'notifPrefAnnouncement', 'notifPrefRelease',
        'notifPrefFeedbackReceived', 'notifPrefFeedbackResolved', 'notifPrefRatingRequested', 'notifPrefKbUpdateDue',
        'notifPrefPubProposed', 'notifPrefPubReviewRequested', 'notifPrefPubRecommendation',
        'notifPrefPubReviewDue', 'notifPrefPubAccepted', 'notifPrefPubDeclined',
        'notifPrefTechReportReviewing', 'notifPrefTechReportResolved',
        'notifDeliveryEmail', 'notifEmailAddressLabel',
    ],
};

const FIXED_WORDS: Partial<Record<SettingsTab, readonly string[]>> = {
    connectors: ['API', 'Confluence'],
};

/** The search keywords of one section, in the session language. */
export function userSettingsKeywords(section: SettingsTab, t: (key: string) => string): string[] {
    return [...USER_SETTINGS_SEARCH_KEYS[section].map(t), ...(FIXED_WORDS[section] ?? [])];
}
