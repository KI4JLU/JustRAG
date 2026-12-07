import { memo, useId, useState } from 'react';
import { Alert, Badge, BreadcrumbBack, Button, PanelSection, SettingsRow, Skeleton, Stack } from '@ki4jlu/design-system';
import axios from 'axios';
import { useAdminAgentSettings, type PluginForm, type PluginSelection } from '../../../contexts/AdminAgentSettingsContext';
import { useTheme } from '../../../contexts/ThemeContext';
import { adminPluginsUrl, usePluginRead, usePluginRowCount, type PluginSummary } from '../../../hooks/useAgentPlugins';
import { userErrorMessage } from '../../../utils/userErrors';
import { FieldRow } from '../../form/SettingsFieldRow';
import { useRepositoryCredential } from '../../../hooks/useRepositoryCredential';
import { PluginSourceFields, PluginSyncStatus } from './PluginSourceFields';
import { FooterActions } from '../FooterActions';

export interface PluginPageProps {
    footerSlot?: HTMLElement | null;
    onBack: () => void;
}

export function PluginHeader({ title, onBack, busy }: { title: string; onBack: () => void; busy?: boolean }) {
    const { t } = useTheme();
    return <Stack gap="sm" align="start">
        <BreadcrumbBack trail={[t('adminTabAgents'), title]} labels={{ nav: t('breadcrumbNav'), back: t('backTo') }}
            disabled={busy} onClick={onBack} />
        <h3 tabIndex={-1} ref={focusTitle} className="break-all">{title}</h3>
    </Stack>;
}
function focusTitle(title: HTMLElement | null) { title?.focus(); }

const PluginRow = memo(function PluginRow({ item, onEdit, restoreFocus }: { item: PluginSummary; restoreFocus: boolean; onEdit: (item: PluginSelection) => void }) {
    const { t } = useTheme();
    return <SettingsRow className="[content-visibility:auto] [contain-intrinsic-size:auto_8rem]" label={<strong className="break-all">{item.name}</strong>} description={item.description}>
        <Stack gap="sm" className="break-all">
            <span>{item.repository_url} · {item.branch}</span>
            <Stack direction="row" gap="sm" wrap>
                <Badge>{t(item.state === 'synced' ? 'pluginSynced' : 'pluginDraft')}</Badge>
                {item.newest_commit && item.newest_commit !== item.live_commit && <Badge>{t('pluginNeedsReview')}</Badge>}
                <Button variant="outline" size="sm" ref={restoreFocus ? focusTitle : undefined} aria-label={t('edit') + ' · ' + item.name} onClick={() => onEdit(item)}>{t('edit')}</Button>
                <span>{t(item.enabled ? 'enabled' : 'pluginOff')} · {t(item.available_to === 'admins' ? 'admAgentAdmins' : 'admAgentAll')}</span>
            </Stack>
            <PluginSyncStatus item={item} />
            <small>{item.agent_count} {t(item.agent_count === 1 ? 'pluginAgent' : 'pluginAgents')} ·{' '}
                {item.skill_count} {t(item.skill_count === 1 ? 'pluginSkill' : 'pluginSkills')} ·{' '}
                {item.connector_count} {t(item.connector_count === 1 ? 'pluginConnector' : 'pluginConnectors')}</small>
        </Stack>
    </SettingsRow>;
});

export function PluginCatalog({ onEdit, onAdd, footerSlot, returnTo }: {
    returnTo?: string;
    onEdit: (item: PluginSelection) => void; onAdd: () => void; footerSlot?: HTMLElement | null;
}) {
    const { t } = useTheme();
    const { data, error, reload } = usePluginRead<PluginSummary[]>(adminPluginsUrl);
    const count = usePluginRowCount(data?.length ?? 0);
    const focusAdd = returnTo === 'add' || (data && returnTo && !data.some(item => item.id === returnTo));
    return <PanelSection title={t('plugins')}>
        {error ? <Alert tone="error">{userErrorMessage(error, t)} <Button variant="outline" onClick={reload}>{t('refresh')}</Button></Alert>
            : !data ? <Skeleton aria-label={t('loading')} className="h-16" />
            : data.length ? data.slice(0, count).map(item => <PluginRow key={item.id} item={item} onEdit={onEdit} restoreFocus={returnTo === item.id} />)
            : <p>{t('pluginEmpty')}</p>}
        <FooterActions slot={footerSlot}><Button variant="outline" ref={focusAdd ? focusTitle : undefined} onClick={onAdd}>{t('pluginAdd')}</Button></FooterActions>
    </PanelSection>;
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
