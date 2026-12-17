/** How many admins a topic's card and info dialog name before „+n weitere". */
const SHOWN_ADMINS = 3;

/** The first admins by name, the rest as „+n weitere". */
export function adminNames(admins: string[], t: (key: string) => string): string {
    const more = admins.length - SHOWN_ADMINS;
    return admins.slice(0, SHOWN_ADMINS).join(', ')
        + (more > 0 ? ` ${t('topicMoreAdmins').replace('{n}', String(more))}` : '');
}
