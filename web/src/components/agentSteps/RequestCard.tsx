import type { ReactNode } from 'react';
import { Badge, Card, IconTile, Stack } from '@ki4jlu/design-system';

/**
 * The one card for a request the turn waits on — a tool approval, "no
 * sources found, search the web?", the chat's step limit: icon, title, what
 * it is about, then the request's own content and its actions. It stands
 * below the work log, outside its fold. Once resolved, the request is a row
 * of the log (with its badge), not this card.
 */
export function RequestCard({ icon, title, description, badge, badgeTone = 'warning', children, actions, footnote, testId }: {
    icon: ReactNode;
    title: ReactNode;
    description?: ReactNode;
    /** The state badge at the top right ("Wartet auf Freigabe"). */
    badge?: ReactNode;
    /** The badge's tone: amber while it waits, the decision's once one is made. */
    badgeTone?: 'warning' | 'success' | 'error';
    children?: ReactNode;
    actions?: ReactNode;
    footnote?: ReactNode;
    testId?: string;
}) {
    return (
        <Card className="break-words p-4" data-testid={testId ?? 'request-card'}>
            <Stack gap="md">
                {/* On a phone the badge goes below: beside it, the title broke inside its words. */}
                <Stack direction="row" wrap gap="md" align="start">
                    <IconTile tone="warning" size="md">{icon}</IconTile>
                    <Stack gap="none" className="min-w-40 flex-1">
                        <h2 className="m-0 text-[15px] font-semibold">{title}</h2>
                        {description && <p className="m-0 text-[13px] leading-snug text-on-surface-variant">{description}</p>}
                    </Stack>
                    {badge && <Badge tone={badgeTone}>{badge}</Badge>}
                </Stack>
                {children}
                {actions && <Stack direction="row" wrap gap="sm" align="center">{actions}</Stack>}
                {footnote && <small className="text-xs leading-snug text-on-surface-variant">{footnote}</small>}
            </Stack>
        </Card>
    );
}
