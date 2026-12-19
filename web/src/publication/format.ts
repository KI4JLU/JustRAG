import type { CheckupRule, ProposalStatus } from './api';

/* Texts and dates the publication and feedback views share. */

type T = (key: string) => string;

/** Replaces `{key}` placeholders. */
export const fill = (text: string, values: Record<string, string | number>) =>
    text.replace(/\{(\w+)\}/g, (m, k: string) => (k in values ? String(values[k]) : m));

/**
 * A text that names a KB role: {admin} becomes the role's name from the
 * translations (kbRoleAdmin), so renaming the role renames it here too. The
 * owner shows as that role in the UI and has no name of its own.
 */
export const withRoles = (t: T, key: string, values: Record<string, string | number> = {}) =>
    fill(t(key), { admin: t('kbRoleAdmin'), ...values });

/** A date as the session shows it (dd.mm.yyyy / dd/mm/yyyy). */
export function formatDate(iso: string | undefined, language: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString(language === 'en' ? 'en-GB' : 'de-DE', { day: '2-digit', month: '2-digit', year: 'numeric' });
}

/** An average with one decimal in the session's notation (3,8 / 3.8). */
export function formatAverage(n: number, language: string): string {
    return n.toLocaleString(language === 'en' ? 'en-GB' : 'de-DE', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
}

/** A rule's label. */
export function ruleLabel(rule: CheckupRule, t: T, language: string): string {
    switch (rule.id) {
        case 'ratings': return fill(t('pubRuleRatings'), { n: rule.threshold ?? 0 });
        case 'average': return fill(t('pubRuleAverage'), { n: formatAverage(rule.threshold ?? 0, language) });
        default: return t(`pubRule_${rule.id}`);
    }
}

/** What a rule measured, in one line. */
export function ruleDetail(rule: CheckupRule, t: T, language: string, extra: { unrated?: number; open?: number } = {}): string {
    const v = rule.value ?? 0;
    switch (rule.id) {
        case 'name': return rule.met ? `„${rule.detail ?? ''}“`
            : rule.reason === 'test' ? fill(t('pubRuleNameTest'), { name: rule.detail ?? '' })
            : rule.reason === 'person' ? fill(t('pubRuleNamePerson'), { name: rule.detail ?? '' })
            : t('pubRuleNameMissing');
        case 'description': return rule.met ? fill(t('pubRuleDescriptionValue'), { n: v }) : t('pubRuleDescriptionMissing');
        case 'category': return rule.met ? (rule.detail ?? '') : t('pubRuleCategoryMissing');
        case 'documents': return rule.met
            ? fill(t(v === 1 ? 'pubRuleDocumentsOne' : 'pubRuleDocumentsMany'), { n: v, date: formatDate(rule.detail, language) })
            : t('pubRuleDocumentsMissing');
        case 'failed_files': return rule.met
            ? t('pubRuleFailedNone')
            : fill(t('pubRuleFailedSome'), { n: v, files: (rule.items ?? []).join(', ') });
        case 'ratings': return fill(t(extra.unrated ? 'pubRuleRatingsValueUnrated' : 'pubRuleRatingsValue'), { n: v, u: extra.unrated ?? 0 });
        case 'average': return rule.value === undefined ? t('pubRuleAverageNone') : fill(t('pubRuleAverageValue'), { avg: formatAverage(v, language) });
        case 'open_feedback': return fill(t('pubRuleOpenValue'), { days: rule.threshold ?? 0, open: extra.open ?? 0, overdue: v });
    }
}

/** The status badge text of a proposal. */
export const statusLabel = (s: ProposalStatus, t: T) => t(`pubStatus_${s}`);

/** Tone of a proposal status's badge. */
export function statusTone(s: ProposalStatus): 'primary' | 'info' | 'success' | 'error' | 'neutral' | 'warning' {
    switch (s) {
        case 'submitted': return 'primary';
        case 'in_review': return 'info';
        case 'review_requested': return 'info';
        case 'accepted': return 'success';
        case 'declined': return 'error';
        case 'withdrawn': return 'neutral';
    }
}

