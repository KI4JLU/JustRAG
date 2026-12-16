import { memo, useEffect, useId, useState, type ReactNode } from 'react';
import { FileArchive, GitBranch, Package, Plus, Puzzle, Upload } from 'lucide-react';
import {
    Alert, Badge, BreadcrumbBack, Button, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle,
    PanelSection, Skeleton, Stack,
} from '@ki4jlu/design-system';
import axios from 'axios';
import { useAdminAgentSettings, type PluginForm, type PluginSelection } from '../../../contexts/AdminAgentSettingsContext';
import { useTheme } from '../../../contexts/ThemeContext';
import { adminPluginsUrl, usePluginRead, usePluginRowCount, type PluginSummary } from '../../../hooks/useAgentPlugins';
import { userErrorMessage } from '../../../utils/userErrors';
import { FieldRow } from '../../form/SettingsFieldRow';
import { useRepositoryCredential } from '../../../hooks/useRepositoryCredential';
import { PluginSourceFields } from './PluginSourceFields';
import { FooterActions } from '../FooterActions';
import { PluginZipDropzone } from './PluginUpload';
import { usePluginZipUpload } from '../../../hooks/usePluginZipUpload';

export interface PluginPageProps {
    footerSlot?: HTMLElement | null;
    onBack: () => void;
}

export function PluginHeader({ title, onBack, busy, description, badges }: {
    title: string; onBack: () => void; busy?: boolean; description?: ReactNode; badges?: ReactNode;
}) {
    const { t } = useTheme();
    return <Stack gap="sm" align="start">
        <BreadcrumbBack trail={[t('adminTabAgents'), title]} labels={{ nav: t('breadcrumbNav'), back: t('backTo') }}
            disabled={busy} onClick={onBack} />
        <Stack direction="row" gap="sm" align="center" wrap>
            <h3 tabIndex={-1} ref={focusTitle} className="m-0 break-all text-lg font-semibold">{title}</h3>
            {badges}
        </Stack>
        {description && <p className="m-0 text-sm text-on-surface-variant">{description}</p>}
    </Stack>;
}
function focusTitle(title: HTMLElement | null) { title?.focus(); }

/** The repository without its scheme: what tells two plugins apart at a glance. */
function repositoryLabel(url: string) {
    return url.replace(/^https?:\/\//i, '').replace(/\.git$/i, '');
}

/** What the list says about a plugin's state, most pressing first. */
export function PluginStateBadge({ item }: { item: PluginSummary }) {
    const { t } = useTheme();
    const failed = item.last_sync_status === 'failed';
    const review = !!item.newest_commit && item.newest_commit !== item.live_commit;
    return <>
        {failed && <Badge tone="error">{t('pluginSyncFailed')}</Badge>}
        {review && <Badge tone="warning">{t('pluginNeedsReview')}</Badge>}
        {!failed && !review && (item.state !== 'synced' ? <Badge>{t('pluginDraft')}</Badge>
            : !item.enabled ? <Badge>{t('pluginOff')}</Badge>
            : <Badge tone="success">{t(item.source === 'git' ? 'pluginSynced' : 'pluginActive')}</Badge>)}
    </>;
}

function countLabel(t: (key: string) => string, n: number, one: string, many: string) {
    return n + ' ' + t(n === 1 ? one : many);
}

const PluginRow = memo(function PluginRow({ item, onEdit, restoreFocus, busy }: { item: PluginSummary; restoreFocus: boolean; busy: boolean; onEdit: (item: PluginSelection) => void }) {
    const { t } = useTheme();
    const LocalIcon = item.source === 'platform' ? Package : FileArchive;
    const meta = [
        item.source === 'git' ? item.branch : t(item.source === 'platform' ? 'pluginPlatform' : 'pluginUploaded'),
        item.agent_count > 0 && countLabel(t, item.agent_count, 'pluginAgent', 'pluginAgents'),
        item.skill_count > 0 && countLabel(t, item.skill_count, 'pluginSkill', 'pluginSkills'),
        item.connector_count > 0 && countLabel(t, item.connector_count, 'pluginConnector', 'pluginConnectors'),
        t(item.available_to === 'admins' ? 'admAgentAdmins' : 'admAgentAll'),
    ].filter(Boolean).join(' · ');
    return <Item size="sm" role="listitem" className="rounded-none border-transparent border-b-outline-variant px-0 [content-visibility:auto] [contain-intrinsic-size:auto_5rem]">
        <ItemMedia><IconTile tone="primary" size="lg"><Puzzle aria-hidden="true" /></IconTile></ItemMedia>
        <ItemContent>
            <ItemTitle className="break-all">{item.name}</ItemTitle>
            {item.description && <ItemDescription>{item.description}</ItemDescription>}
            <ItemDescription className="text-xs">
                {item.repository_url ? <>
                    <GitBranch aria-hidden="true" className="mr-1 inline size-3 align-[-1px]" />
                    <code className="break-all">{repositoryLabel(item.repository_url)}</code>{' · ' + meta}
                </> : <><LocalIcon aria-hidden="true" className="mr-1 inline size-3 align-[-1px]" />{meta}</>}
            </ItemDescription>
        </ItemContent>
        <ItemActions>
            <PluginStateBadge item={item} />
            <Button variant="outline" size="sm" disabled={busy} ref={restoreFocus ? focusTitle : undefined} aria-label={t('edit') + ' · ' + item.name} onClick={() => onEdit(item)}>{t('edit')}</Button>
        </ItemActions>
    </Item>;
});

export function PluginCatalog({ onEdit, onAdd, onCount, footerSlot, returnTo }: {
    returnTo?: string; onCount?: (count: number | undefined) => void;
    onEdit: (item: PluginSelection) => void; onAdd: () => void; footerSlot?: HTMLElement | null;
}) {
    const { t } = useTheme();
    const { data, error, reload } = usePluginRead<PluginSummary[]>(adminPluginsUrl);
    const total = data?.length;
    const count = usePluginRowCount(total ?? 0);
    useEffect(() => { onCount?.(total); }, [onCount, total]);
    const focusAdd = returnTo === 'add' || (data && returnTo && !data.some(item => item.id === returnTo));
    // A new upload opens its draft for review, as a new Git plugin opens for its first sync.
    const zip = usePluginZipUpload(undefined, (result, file) => onEdit({ id: result.id, name: file.name.replace(/\.zip$/i, '') }));
    return <Stack gap="lg">
        <PanelSection title={t('plugins')}>
            {error ? <Alert tone="error">{userErrorMessage(error, t)} <Button variant="outline" onClick={reload}>{t('refresh')}</Button></Alert>
                : !data ? <Skeleton aria-label={t('loading')} className="h-16" />
                : data.length ? <div role="list">{data.slice(0, count).map(item => <PluginRow key={item.id} item={item} onEdit={onEdit} busy={zip.busy} restoreFocus={returnTo === item.id} />)}</div>
                : <p className="m-0 text-sm text-on-surface-variant">{t('pluginEmpty')}</p>}
        </PanelSection>
        <PanelSection title={t('pluginUpload')} hint={t('pluginUploadHelp')}>
            <PluginZipDropzone zip={zip} title={t('pluginUploadTitle')} hint={t('pluginUploadHint')} />
        </PanelSection>
        <FooterActions slot={footerSlot}>
            <Button variant="outline" disabled={zip.busy} onClick={zip.browse}><Upload aria-hidden="true" />{t('pluginUpload')}</Button>
            <Button ref={focusAdd ? focusTitle : undefined} disabled={zip.busy} onClick={onAdd}><Plus aria-hidden="true" />{t('pluginAdd')}</Button>
        </FooterActions>
    </Stack>;
}

export function AddPlugin({ onBack, onCreated, footerSlot, form }: PluginPageProps & {
    onCreated: (item: PluginSelection) => void; form: Extract<PluginForm, { kind: 'add' }>;
}) {
    const { t } = useTheme();
    const id = useId();
    const { pluginBusy: busy, setPluginBusy: setBusy, setPluginForm } = useAdminAgentSettings();
    const { name, repository, branch } = form;
    const credential = useRepositoryCredential();
    const [error, setError] = useState('');
    return <Stack asChild><form id={id} method="post" noValidate onSubmit={async e => {
        e.preventDefault();
        if (busy) return;
        const auth = credential.take();
        if (!e.currentTarget.reportValidity()) return;
        setBusy(true);
        setError('');
        try {
            const { data } = await axios.post<{ id: string }>(adminPluginsUrl, {
                name: name.trim(), repository_url: repository.trim(), branch: branch.trim(),
                ...(auth && { credential: auth }), ...(form.schedule && { sync_schedule: form.schedule }),
                ...(form.autoActivate !== undefined && { auto_activate: form.autoActivate }),
            });
            setBusy(false);
            onCreated({ id: data.id, name: name.trim() });
        } catch (failure) {
            setError(userErrorMessage(failure, t));
            setBusy(false);
        }
    }}>
        <PluginHeader title={t('pluginAdd')} onBack={onBack} busy={busy} />
        <FieldRow required label={t('asstName')} value={name} disabled={busy} onChange={e => setPluginForm({ ...form, name: e.target.value })} />
        <PluginSourceFields form={form} busy={busy} credential={credential} />
        {error && <Alert tone="error">{error}</Alert>}
        <FooterActions slot={footerSlot}>
            <Button type="button" variant="outline" onClick={onBack} disabled={busy}>{t('cancel')}</Button>
            <Button type="submit" form={id} disabled={busy || !name.trim() || !repository.trim() || !branch.trim()}>{t('pluginAdd')}</Button>
        </FooterActions>
    </form></Stack>;
}
