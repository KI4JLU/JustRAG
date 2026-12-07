import { memo, useState } from 'react';
import { Alert, AlertDescription, Badge, Button, Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle, CodeBlock, Collapsible, CollapsibleContent, CollapsibleTrigger, Stack } from '@ki4jlu/design-system';
import { approvalTool, type AgentInterrupt, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import { useTheme } from '../../contexts/ThemeContext';

export function AgentApproval({ pause, decision, allowChat, busy, onChoose }: {
  pause: AgentInterrupt; decision?: ToolDecision; allowChat: boolean; busy: boolean; onChoose: (decision: ToolDecision) => void;
}) {
  const { t } = useTheme();
  const [expanded, setExpanded] = useState(false);
  const tool = approvalTool(pause);
  const python = tool === 'code_exec';
  const args = pause.metadata?.request?.originalFunctionCall?.args;
  const code = python ? (typeof args?.code === 'string' ? args.code : '') : JSON.stringify(args ?? {}, null, 2);
  return <Card>
    <CardHeader>
      <CardTitle asChild><h2>{python ? t('agentApprovalTitle') : t('agentToolTitle').replace('{tool}', tool)}</h2></CardTitle>
      <CardDescription>{t(python ? 'agentApprovalExplain' : 'agentToolExplain')}</CardDescription>
    </CardHeader>
    <CardContent><Stack gap="sm">
      <Collapsible open={expanded} onOpenChange={setExpanded}>
        <CollapsibleTrigger asChild><Button type="button" variant="ghost" size="sm">
          {python ? t(expanded ? 'agentHideCode' : 'agentShowCode') : t(expanded ? 'agentHideArgs' : 'agentShowArgs')}
        </Button></CollapsibleTrigger>
        <CollapsibleContent><CodeBlock code={code} language={python ? 'Python' : 'JSON'}
          copyLabel={t('copy')} copiedLabel={t('agentCopied')} /></CollapsibleContent>
      </Collapsible>
      <small>{t('agentApprovalPolicy')}</small>
    </Stack></CardContent>
    <CardFooter><Stack direction="row" wrap gap="sm">
      <Button disabled={busy || !code} aria-pressed={decision?.approved && decision.scope === 'once'}
        onClick={() => onChoose({ approved: true, scope: 'once' })}>{t('agentAllowOnce')}</Button>
      {allowChat && <Button variant="outline" disabled={busy || !code} aria-pressed={decision?.approved && decision.scope === 'chat'}
        onClick={() => onChoose({ approved: true, scope: 'chat' })}>{t('agentAllowChat')}</Button>}
      <Button variant="outline" disabled={busy} aria-pressed={decision && !decision.approved}
        onClick={() => onChoose({ approved: false })}>{t('agentDeny')}</Button>
    </Stack></CardFooter>
  </Card>;
}

export const ApprovalResult = memo(function ApprovalResult({ approval }: { approval: QuestionApproval }) {
  const { t } = useTheme();
  const { tool, approved, scope } = approval;
  return <Alert tone={approved ? 'success' : 'neutral'} icon={null}>
    <AlertDescription><Stack direction="row" gap="sm" wrap align="center">
      <Badge>{t(!approved ? 'agentDenied' : scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce')}</Badge>
      {approved ? (tool === 'code_exec' ? t('agentCodeEnvironment') : tool)
        : tool === 'code_exec' ? t('agentCodeDenied') : t('agentToolDenied').replace('{tool}', tool)}
    </Stack></AlertDescription>
  </Alert>;
});
