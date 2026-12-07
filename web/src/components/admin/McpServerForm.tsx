import { useId, useState } from 'react';
import { BreadcrumbBack, Button, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { FieldRow, SelectFieldRow } from '../form/SettingsFieldRow';
import { FooterActions } from './FooterActions';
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
    footerSlot?: HTMLElement | null;
}

export default function McpServerForm({ draft, setDraft, servers, onAdd, onCancel, footerSlot }: Props) {
    const { t } = useTheme();
    const id = useId();
    const [submitted, setSubmitted] = useState(false);
    const name = draft.name.trim();
    const url = draft.url.trim();
    const nameError = !name ? 'admMcpErrEntryName' : servers.some(s => s.name === name) ? 'admMcpNameTaken' : null;
    const validUrl = /^https?:\/\//i.test(url) && URL.canParse(url);
    const validToken = !draft.bearer || Boolean(draft.token.trim());

    return (
        <Stack asChild>
            <form id={id} onSubmit={event => {
                event.preventDefault();
                setSubmitted(true);
                if (nameError || !validUrl || !validToken) return;
                if (draft.bearer) {
                    onAdd({ name, url, headers: { Authorization: MCP_HEADER_MASK } }, draft.token.trim());
                } else {
                    onAdd({ name, url });
                }
            }}>
                <BreadcrumbBack trail={[t('admMcpTitle')]} labels={{ nav: t('breadcrumbNav'), back: t('backTo') }} onClick={onCancel} />
                <h3>{t('admMcpAddServer')}</h3>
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
                <p>{t('admMcpCheckAfterSave')}</p>
                <FooterActions slot={footerSlot}>
                    <Button type="button" variant="outline" onClick={onCancel}>{t('cancel')}</Button>
                    <Button type="submit" form={id}>{t('admMcpAddServer')}</Button>
                </FooterActions>
            </form>
        </Stack>
    );
}
