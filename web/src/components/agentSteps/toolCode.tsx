import { useContext, useEffect, useState } from 'react';
import { CodeBlock, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { ToolCodeContext, type ToolCode } from './toolCodeContext';

/** A code step's detail: the code, loaded when the step is opened. */
export function ToolCodeDetail({ toolCallId }: { toolCallId: string }) {
    const { t } = useTheme();
    const load = useContext(ToolCodeContext);
    const [result, setResult] = useState<ToolCode | 'failed' | null>(null);
    useEffect(() => {
        if (!load) return;
        let live = true;
        load(toolCallId).then(code => { if (live) setResult(code); }, () => { if (live) setResult('failed'); });
        return () => { live = false; };
    }, [load, toolCallId]);
    if (result === 'failed') return <p className="m-0">{t('stepCodeUnavailable')}</p>;
    if (!result) return <Skeleton aria-label={t('stepCodeLoading')} className="h-16" />;
    const python = result.tool === 'code_exec';
    const code = python ? result.code ?? '' : JSON.stringify(result.args ?? {}, null, 2);
    return <CodeBlock code={code} language={python ? 'Python' : 'JSON'} copyLabel={t('copy')} copiedLabel={t('agentCopied')} />;
}
