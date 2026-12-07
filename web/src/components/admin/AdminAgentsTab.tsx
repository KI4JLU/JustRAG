import { Card, Empty, EmptyDescription, EmptyHeader, EmptyTitle, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

export default function AdminAgentsTab() {
    const { t } = useTheme();
    return (
        <Stack>
            <p>{t('adminAgentsIntro')}</p>
            <Card>
                <Empty size="sm">
                    <EmptyHeader>
                        <EmptyTitle>{t('adminAtlasAgent')}</EmptyTitle>
                        <EmptyDescription>{t('adminAtlasAgentEmpty')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            </Card>
        </Stack>
    );
}
