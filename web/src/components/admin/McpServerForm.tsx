import { useId, useState } from 'react';
import { Button, Card, Grid, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { FieldRow, SelectFieldRow } from '../form/SettingsFieldRow';
import { MCP_HEADER_MASK, type McpServerSpec } from './mcpServers';

export interface McpServerDraft {
    name: string;
    url: string;
    bearer: boolean;
    token: string;
}

interface Props {
    draft: McpServerDraft;
    setDraft: (value: McpServerDraft) => void;
    servers: McpServerSpec[];
    onAdd: (server: McpServerSpec, token?: string) => void;
    onCancel: () => void;
}

/** The new server, entered in place at the top of the server list. */
export default function McpServerForm({ draft, setDraft, servers, onAdd, onCancel }: Props) {
    const { t } = useTheme();
    const titleId = useId();
    const [submitted, setSubmitted] = useState(false);
    const name = draft.name.trim();
    const url = draft.url.trim();
    const nameError = !name ? 'admMcpErrEntryName' : servers.some(s => s.name === name) ? 'admMcpNameTaken' : null;
    const validUrl = /^https?:\/\//i.test(url) && URL.canParse(url);
    const validToken = !draft.bearer || Boolean(draft.token.trim());

    return (
        <Card className="border-primary p-4">
            <Stack asChild>
                <form aria-labelledby={titleId} noValidate onSubmit={event => {
                    event.preventDefault();
                    setSubmitted(true);
                    if (nameError || !validUrl || !validToken) return;
                    if (draft.bearer) {
                        onAdd({ name, url, headers: { Authorization: MCP_HEADER_MASK } }, draft.token.trim());
                    } else {
                        onAdd({ name, url });
                    }
                }}>
                    <strong id={titleId}>{t('admMcpNewServer')}</strong>
                    <Grid cols={2}>
                        <FieldRow required label={t('admMcpName')} value={draft.name}
                            error={submitted && nameError ? t(nameError) : undefined}
                            onChange={e => setDraft({ ...draft, name: e.target.value })} />
                        <FieldRow required type="url" label={t('admMcpUrl')} value={draft.url}
                            error={submitted && !validUrl ? t('admMcpHttpUrl') : undefined}
                            onChange={e => setDraft({ ...draft, url: e.target.value })} />
                        <SelectFieldRow label={t('admMcpAuth')} value={draft.bearer ? 'bearer' : 'none'}
                            options={[{ value: 'none', label: t('admMcpNone') }, { value: 'bearer', label: t('admMcpBearer') }]}
                            onValueChange={value => setDraft({ ...draft, bearer: value === 'bearer', token: '' })} />
                        {draft.bearer && <FieldRow required type="password" autoComplete="off" label={t('admMcpToken')} value={draft.token}
                            error={submitted && !validToken ? t('admMcpTokenRequired') : undefined}
                            onChange={e => setDraft({ ...draft, token: e.target.value })} />}
                    </Grid>
                    <Stack direction="row" gap="sm" align="center" wrap>
                        <small className="min-w-0 flex-1 text-on-surface-variant">{t('admMcpCheckAfterSave')}</small>
                        <Button type="button" variant="outline" size="sm" onClick={onCancel}>{t('cancel')}</Button>
                        <Button type="submit" size="sm">{t('admMcpAddServer')}</Button>
                    </Stack>
                </form>
            </Stack>
        </Card>
    );
}
