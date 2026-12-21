import { createElement, useMemo, useState, type ReactNode } from 'react';
import { Bot, CircleCheck, CircleStop, FileText, Library, Lock, Shapes, SquareSlash, Users } from 'lucide-react';
import {
  Badge, Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, SidebarCard, SidebarCardList, SidebarPanel, SidebarSection, Stack, type SidebarItemStatus,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useFilePanel } from '../../contexts/FilePanelContext';
import type { KnowledgeBase, Message, MessageAttachment } from '../../types';
import { previewKindOf } from '../../utils/previewKind';
import { userErrorMessage } from '../../utils/userErrors';
import { toolNoun } from '../agentSteps/buildSteps';
import { answerFiles } from './answerFiles';
import { sourceIconFor } from '../sidebar/sourceIconFor';
import { downloadAnswerFile } from './downloadFile';
import { chatSkills, chatSubagents, type SubagentState } from './chatCapabilities';

export type AgentChatStatus = 'idle' | 'ready' | 'answering' | 'waiting' | 'limit' | 'readOnly';

interface Props {
  status: AgentChatStatus;
  messages: readonly Message[];
  /** The topic the chat is bound to; `null` while a bound topic cannot be read. */
  kb?: KnowledgeBase | null;
  /** A file was opened beside the chat: the card makes room. */
  onFileOpened?: () => void;
}

/** The card's sections, in the order it shows them. */
type DetailsSectionId = 'resources' | 'results' | 'subagents' | 'skills';
const DETAILS_SECTIONS: readonly DetailsSectionId[] = ['resources', 'results', 'subagents', 'skills'];

const SECTION_LABEL: Record<DetailsSectionId, string> = {
  resources: 'detailsResources', results: 'detailsResults', subagents: 'detailsSubagents', skills: 'detailsSkills',
};
const SUBAGENT_LABEL: Record<SubagentState, string> = {
  running: 'detailsSubagentRunning', waiting: 'detailsSubagentWaiting', done: 'detailsSubagentDone',
  failed: 'detailsSubagentFailed', stopped: 'detailsSubagentStopped',
};
const SUBAGENT_GLYPH: Partial<Record<SubagentState, SidebarItemStatus>> = { running: 'running', waiting: 'attention', failed: 'failed' };
const SUBAGENT_MARK: Partial<Record<SubagentState, typeof CircleCheck>> = { done: CircleCheck, stopped: CircleStop };

/** The file's type as a glyph (the source lists' icons). */
function fileIcon(file: MessageAttachment) {
  return createElement(sourceIconFor({ name: file.name, type: file.mime ?? '', origin: '' }), { 'aria-hidden': true });
}

/** A meaningful trailing mark: an icon named for screen readers. */
function mark(Icon: typeof CircleCheck | undefined, label: string) {
  return Icon && <Icon role="img" aria-label={label} />;
}

/**
 * The agent chat's details in the frame's card at the top right: what the agent works with (Ressourcen),
 * what it made (Ergebnisse), whom it gave work to (Unteragenten) and which skills it used.
 */
export function AgentChatDetails({ status, messages, kb, onFileOpened }: Props) {
  const { t } = useTheme();
  const toast = useToast();
  const panel = useFilePanel();
  const [folded, setFolded] = useState<readonly string[]>([]);
  const turn = status === 'answering' ? 'answering' : status === 'waiting' ? 'waiting' : 'settled';
  const files = useMemo(() => answerFiles(messages), [messages]);
  const subagents = useMemo(() => chatSubagents(messages, turn), [messages, turn]);
  const skills = useMemo(() => chatSkills(messages), [messages]);

  const value = (text: ReactNode) => <Badge appearance="text">{text}</Badge>;

  const openFile = (file: MessageAttachment) => {
    if (panel && previewKindOf({ name: file.name, type: file.mime })) {
      panel.open(file);
      onFileOpened?.();
      return;
    }
    void downloadAnswerFile(file).catch(error => toast.error(userErrorMessage(error, t, { fallbackKey: 'downloadFailed' })));
  };

  // A section with nothing in it is left out.
  const section = (id: DetailsSectionId, count: number, rows: ReactNode) => count > 0 && (
    <SidebarSection key={id} label={t(SECTION_LABEL[id])} count={count} open={!folded.includes(id)}
      onOpenChange={open => setFolded(prev => open ? prev.filter(key => key !== id) : [...prev, id])}>
      <SidebarCardList>{rows}</SidebarCardList>
    </SidebarSection>
  );

  const render: Record<DetailsSectionId, () => ReactNode> = {
    results: () => section('results', files.length, files.length > 0 && files.map(file => (
      <SidebarCard key={JSON.stringify([file.userFileId, file.name])} title={file.name}
        // A glyph, not the wider type badge: every row's title starts on one line.
        icon={fileIcon(file)} onOpen={() => openFile(file)} />
    ))),
    subagents: () => section('subagents', subagents.length, subagents.length > 0 && subagents.map((run, index) => (
      <SidebarCard key={`${run.id}:${index}`} icon={<Bot aria-hidden="true" />} title={run.name || toolNoun(t, run.tool)}
        // The run's state stands at the row's end: the chat history's glyph while it works, waits or
        // failed (named by statusLabel), a check once done, a stop sign once stopped (named for screen readers).
        status={SUBAGENT_GLYPH[run.state]} statusLabel={t(SUBAGENT_LABEL[run.state])} statusSlot="indicator"
        indicator={mark(SUBAGENT_MARK[run.state], t(SUBAGENT_LABEL[run.state]))}
        muted={run.state === 'stopped'} />
    ))),
    resources: () => {
      const scope = kb?.visibility === 'public' || kb?.isGlobal ? t('visibilityPublic') : (kb?.memberCount ?? 1) > 1 ? t('detailsScopeShared') : t('detailsScopePrivate');
      const access = kb?.myRole === 'owner' ? t('kbRoleOwner') : kb?.myRole === 'admin' ? t('kbRoleAdmin') : kb?.myRole === 'edit' ? t('kbRoleEdit') : t('detailsAccessRead');
      return section('resources', kb ? 1 : 0, kb && <>
        <SidebarCard icon={<Library aria-hidden="true" />} title={kb.name} />
        <SidebarCard icon={<Users aria-hidden="true" />} title={t('detailsScope')} extra={value(scope)} />
        {kb.fileCount !== undefined && <SidebarCard icon={<FileText aria-hidden="true" />} title={t('detailsDocuments')} extra={value(kb.fileCount)} />}
        <SidebarCard icon={<Lock aria-hidden="true" />} title={t('detailsAccess')} extra={value(access)} />
      </>);
    },
    skills: () => section('skills', skills.length, skills.length > 0 && skills.map(skill => (
      <SidebarCard key={skill.name} icon={<SquareSlash aria-hidden="true" />} title={skill.name}
        extra={skill.count > 1 ? value(`×${skill.count}`) : undefined} />
    ))),
  };

  const sections = DETAILS_SECTIONS.map(id => render[id]()).filter(Boolean);
  return (
    <SidebarPanel density="compact">
      {sections.length > 0 ? (
        <Stack asChild gap="none">
          <ul className="m-0 list-none p-0" data-sidebar-card-groups="">{sections}</ul>
        </Stack>
      ) : (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon"><Shapes aria-hidden="true" /></EmptyMedia>
            <EmptyTitle>{t('detailsEmptyTitle')}</EmptyTitle>
            <EmptyDescription>{t('detailsEmpty')}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}
    </SidebarPanel>
  );
}
