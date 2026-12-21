import { memo, useId, useState } from 'react';
import { Alert, Button, PanelSection, SettingsRow, Skeleton, Switch } from '@ki4jlu/design-system';
import axios from 'axios';
import { useTheme } from '../../contexts/ThemeContext';
import { userPluginsUrl, usePluginRead, usePluginRowCount, type UserPlugin } from '../../hooks/useAgentPlugins';
import { userErrorMessage } from '../../utils/userErrors';

const Capability = memo(function Capability({ plugin }: { plugin: UserPlugin }) {
    const { t } = useTheme();
    const [enabled, setEnabled] = useState(plugin.enabled);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const id = useId();
    async function change(next: boolean) {
        setBusy(true);
        setError(null);
        try {
            await axios.put(userPluginsUrl, { id: plugin.id, enabled: next });
            setEnabled(next);
        } catch (failure) {
            setError(failure);
        } finally {
            setBusy(false);
        }
    }
    return <SettingsRow label={plugin.name} labelId={id} description={plugin.description}
        control={<Switch aria-labelledby={id} checked={enabled} disabled={busy} onCheckedChange={change} />}>
        {error != null && <Alert tone="error">{userErrorMessage(error, t)}</Alert>}
    </SettingsRow>;
});

export function UserPluginCapabilities() {
    const { t } = useTheme();
    const { data, error, reload } = usePluginRead<UserPlugin[]>(userPluginsUrl);
    const count = usePluginRowCount(data?.length ?? 0);
    if (error) return <Alert tone="warning">{userErrorMessage(error, t)} <Button variant="outline" onClick={reload}>{t('refresh')}</Button></Alert>;
    if (!data) return <Skeleton className="h-12" aria-label={t('loading')} />;
    if (!data.length) return null;
    return <PanelSection title={t('pluginCapabilities')} hint={t('pluginAvailableHelp')}>
        {data.slice(0, count).map(plugin => <Capability key={plugin.id} plugin={plugin} />)}
    </PanelSection>;
}
