import { memo, useCallback, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import { Alert, Badge, Button, PanelSection, SettingsRow, Skeleton, Stack, SwitchRow } from '@ki4jlu/design-system';
import { useAdminAgentSettings, type PluginForm } from '../../../contexts/AdminAgentSettingsContext';
import { useTheme } from '../../../contexts/ThemeContext';
import { useModalContext } from '../../../contexts/ModalContext';
import { adminPluginsUrl, connectorKey, usePluginRead, type ConnectorEdit, usePluginRowCount, type PluginDetail, type ConnectorSetting } from '../../../hooks/useAgentPlugins';
import { errorInfo, type ErrorInfo, userErrorMessage } from '../../../utils/userErrors';
import { SelectFieldRow } from '../../form/SettingsFieldRow';
import { FooterActions } from '../FooterActions';
import { PluginHeader, type PluginPageProps } from './PluginCatalog';
import { PluginSnapshotView } from './PluginSnapshotView';

interface EditorProps extends PluginPageProps {
    form: Extract<PluginForm, { kind: 'edit' }>;
}

export function PluginEditor(props: EditorProps) {
    const { t } = useTheme();
    const { pluginBusy } = useAdminAgentSettings();
    const url = adminPluginsUrl + '/' + encodeURIComponent(props.form.item.id);
    const { data, error, reload } = usePluginRead<PluginDetail>(url);
    if (data) return <Editor {...props} detail={data} url={url} />;
    return <Stack>
        <PluginHeader title={props.form.item.name} busy={pluginBusy} onBack={props.onBack} />
        {error ? <Alert tone="error">{userErrorMessage(error, t)}</Alert> : <Skeleton aria-label={t('loading')} className="h-20" />}
        <FooterActions slot={props.footerSlot}>
            <Button variant="outline" disabled={pluginBusy} onClick={props.onBack}>{t('done')}</Button>
            {error != null && <Button onClick={reload}>{t('refresh')}</Button>}
        </FooterActions>
    </Stack>;
}

const RevisionRow = memo(function RevisionRow({ revision, live, newest, blocked, onActivate }: {
    revision: PluginDetail['revisions'][number]; live: boolean; newest: boolean; blocked: boolean; onActivate: (commit: string) => void;
}) {
    const { t, language } = useTheme();
    return <SettingsRow label={<code className="break-all">{revision.commit}</code>}
        description={<time dateTime={revision.fetched_at}>{new Date(revision.fetched_at).toLocaleString(language)}</time>}>
        <Stack align="start">{live ? <Badge>{t('pluginLive')}</Badge> : newest ? <Badge>{t('pluginDraft')}</Badge>
            : <Button variant="outline" disabled={blocked} onClick={() => onActivate(revision.commit)}><span className="whitespace-normal">{t('pluginRollback')}</span></Button>}</Stack>
    </SettingsRow>;
});

function Editor({ detail, url, onBack, form, footerSlot }: EditorProps & { detail: PluginDetail; url: string }) {
    const { t } = useTheme();
    const { showConfirm } = useModalContext();
    const { pluginBusy: busy, setPluginBusy: setBusy, setPluginForm, pluginDirty } = useAdminAgentSettings();
    const enabled = form.enabled ?? detail.enabled;
    const availability = form.availability ?? detail.available_to;
    const edits = form.connectors;
    const credentialForm = useRef<HTMLFormElement | null>(null);
    const [hasPendingToken, setHasPendingToken] = useState(false);
    const dirty = pluginDirty || hasPendingToken;
    const [error, setError] = useState<ErrorInfo | null>(null);
    const bindCredentialForm = useCallback((node: HTMLFormElement | null) => {
        credentialForm.current = node;
        if (!node) setHasPendingToken(false);
    }, []);
    function updatePendingTokens() {
        const fields = credentialForm.current?.elements ?? [];
        setHasPendingToken(Array.from(fields).some(field => field instanceof HTMLInputElement && field.type === 'password' && !!field.value));
    }
    const [review, setReview] = useState(detail.draft ? 'draft' : 'live');
    const snapshot = review === 'draft' ? detail.draft : detail.live;
    const revisions = detail.revisions ?? [];
    const count = usePluginRowCount(revisions.length);
    const settings = useMemo(() => new Map(detail.connector_settings?.map(c => [connectorKey(c.name, c.url), c])), [detail.connector_settings]);

    function editConnector(saved: ConnectorSetting, value: ConnectorEdit) {
        const key = connectorKey(saved.name, saved.url);
        const connectors = { ...edits };
        if (value.enabled === saved.enabled && value.policy === saved.policy && value.bearer_token !== '') delete connectors[key];
        else connectors[key] = { name: saved.name, url: saved.url, enabled: value.enabled, policy: value.policy,
            ...(value.bearer_token === '' && { bearer_token: '' }) };
        setPluginForm({ ...form, connectors });
    }

    const run = useCallback(async (action: () => Promise<unknown>, finish: () => void) => {
        setBusy(true);
        setError(null);
        try {
            await action();
            setBusy(false);
            finish();
        } catch (failure) {
            const { status, code } = errorInfo(failure);
            setError({ status, code });
            setBusy(false);
        }
    }, [setBusy]);

    const refreshDetail = useCallback(() => {
        setPluginForm(current => current?.kind === 'edit' && current.item.id === detail.id
            ? { ...current, generation: current.generation + 1 } : current);
    }, [setPluginForm, detail.id]);
    const activate = useCallback((commit: string) => {
        void run(() => axios.post(url + '/activate', { commit }), refreshDetail);
    }, [run, url, refreshDetail]);

    function save() {
        if (busy || !dirty) return;
        const changes = { ...edits };
        for (const [name, { url }] of Object.entries(snapshot?.connectors ?? {})) {
            const key = connectorKey(name, url);
            const field = credentialForm.current?.elements.namedItem(key);
            if (!(field instanceof HTMLInputElement) || !field.value) continue;
            const configured = changes[key] ?? settings.get(key);
            changes[key] = { name, url, enabled: configured?.enabled ?? false, policy: configured?.policy ?? 'always_ask',
                bearer_token: field.value };
            field.value = '';
        }
        setHasPendingToken(false);
        const connectors = Object.values(changes);
        void run(() => axios.put(url, { enabled, available_to: availability, ...(connectors.length > 0 && { connectors }) }), onBack);
    }

    async function remove() {
        if (await showConfirm(t('pluginDeleteConfirm').replace('{name}', () => detail.name), t('pluginDelete'),
            { tone: 'destructive', confirmLabel: t('delete') })) void run(() => axios.delete(url), onBack);
    }

    return <Stack className="break-words">
        <PluginHeader title={detail.name} onBack={onBack} busy={busy} />
        {detail.description && <p>{detail.description}</p>}
        <SettingsRow label={t('pluginRepo')} description={<span className="break-all">{detail.repository_url} · {detail.branch}</span>}>
            <Stack align="start"><Button variant="outline" disabled={busy || dirty}
                onClick={() => void run(() => axios.post(url + '/sync'), refreshDetail)}>
                <span className="whitespace-normal break-all">{t('pluginSync')}</span>
            </Button></Stack>
        </SettingsRow>
        <SettingsRow label={t('pluginLive')}><code className="break-all">{detail.live_commit ?? t('pluginNoCommit')}</code></SettingsRow>
        <SettingsRow label={t('pluginNewest')}><code className="break-all">{detail.newest_commit ?? t('pluginNoCommit')}</code></SettingsRow>
        <SwitchRow label={t('pluginEnabled')} checked={enabled} onCheckedChange={next => setPluginForm({ ...form, enabled: next === detail.enabled ? undefined : next })} disabled={busy} />
        <SelectFieldRow stacked label={t('admAgentAvailability')} value={availability} disabled={busy}
            options={[{ value: 'all', label: t('admAgentAll') }, { value: 'admins', label: t('admAgentAdmins') }]}
            onValueChange={value => setPluginForm({ ...form, availability: value === detail.available_to ? undefined : value as PluginDetail['available_to'] })} />
        {detail.draft && detail.newest_commit && <SettingsRow label={t('pluginDraft')} description={t('pluginWaiting')}>
            <Stack align="start"><Button disabled={busy || dirty || review !== 'draft'} onClick={() => activate(detail.newest_commit!)}>{t('pluginActivate')}</Button></Stack></SettingsRow>}
        {detail.draft && detail.live && <SelectFieldRow stacked label={t('pluginReview')} value={review} onValueChange={setReview}
            options={[{ value: 'draft', label: t('pluginDraft') }, { value: 'live', label: t('pluginLive') }]} />}
        {snapshot && <PluginSnapshotView key={review} snapshot={snapshot} settings={settings} edits={edits} onChange={editConnector} disabled={busy}
            otherSnapshot={review === 'draft' ? detail.live : detail.draft} otherLabel={t(review === 'draft' ? 'pluginLive' : 'pluginDraft')}
            credentialFormRef={bindCredentialForm} onTokenChange={updatePendingTokens} onSave={save} />}
        {!!revisions.length && <PanelSection title={t('pluginHistory')}>{revisions.slice(0, count).map(revision =>
            <RevisionRow key={revision.commit} revision={revision} live={revision.commit === detail.live_commit}
                newest={revision.commit === detail.newest_commit} blocked={busy || dirty} onActivate={activate} />)}</PanelSection>}
        {error != null && <Alert tone="error">{userErrorMessage(error, t)}</Alert>}
        <FooterActions slot={footerSlot}>
            <Button variant="destructive" onClick={remove} disabled={busy}>{t('pluginDelete')}</Button>
            <Button variant="outline" onClick={onBack} disabled={busy}>{t(dirty ? 'cancel' : 'done')}</Button>
            <Button onClick={save} disabled={!dirty || busy}>{t('save')}</Button>
        </FooterActions>
    </Stack>;
}
