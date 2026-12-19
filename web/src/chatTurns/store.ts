import { INTERIM_TEXT_EVENT, SeededThinking, ToolStepTracker, unmovedText, withNote } from './toolSteps';
import { SUBAGENT_STEP_EVENT, withSubagentStep } from '../components/agentSteps/subagents';
import { PluginActivityTracker } from './pluginActivity';
import { agentAttachments, approvalKey, postAgentTurn, type AgentActivity, type AgentCheckpoint, type AgentResume, type QuestionApproval } from './agent';
import { httpErrorFrom } from '../utils/userErrors';
import { API_BASE_URL, authFetch } from '../api';
import type { ChatEntry, ChatTurnEvent, ChatTurnReason, ChatTurnStatus, ChatTurnSummary, Message, TrajectoryEvent } from '../types';
import { nextChatRead } from '../utils/chatReadSequence';
import { buildMessageMap, getPathToRoot } from '../utils/messageTree';
import { applyAnswerFrame, reconcileAnswerPatch, savedAnswerMetadata, type TurnAnswer } from './answer';
import { fetchChatMessages } from './messages';
import { readTurnStream } from './stream';

interface TurnSnapshot {
  id: string;
  chatId: string;
  questionMessageId: string;
  answerMessageId: string;
  status: ChatTurnStatus;
  reason?: ChatTurnReason;
  completionRevision: number;
  cursor: number;
  content: string;
  postResponsePending?: boolean;
  stateSnapshot?: { snapshot?: AgentCheckpoint & { contextCompacting?: boolean } };
  approvalPending?: boolean;
  queued?: boolean;
  /** When a running turn's work started (ISO), for the work log's clock after a reload. */
  workStartedAt?: string;
}

interface OptimisticMessages {
  question?: Message;
  answer: Message;
}

interface Attachment {
  controller: AbortController;
  cursor: number;
  optimistic?: OptimisticMessages;
  historySettled?: boolean;
  settlement?: ChatTurnSummary;
  reconciling?: Promise<void>;
  agui?: boolean;
}

interface Marker {
  turn: ChatTurnSummary | null;
  unread: boolean;
  manualUnread: boolean;
  manualUnreadRevision: number;
  pending?: true;
}

type Listener = () => void;

/** How long a chat nobody views keeps its streams (HTTP/1.1 allows six per host, for all tabs). */
const LEAVE_MS = 5_000;

interface ReadReceipt {
  revision: number;
  manualUnreadRevision: number;
  controller: AbortController;
  request?: Promise<Response>;
}

interface PendingReadState {
  unread: boolean;
  preview: Marker;
}

interface MarkerObservation {
  version: number;
  manualUnread?: boolean;
  manualUnreadRevision?: number;
  sequenced?: boolean;
}

interface ReadSuppression {
  revision: number;
  legacyAnswerId?: string;
}

function manualRevisionFrom(response: Response, fallback: number): number {
  const revision = response.headers.get('X-Chat-Manual-Unread-Revision');
  return revision === null ? fallback : Number(revision);
}

function chatPath(chatId: string): string {
  return `${API_BASE_URL}/api/chats/${encodeURIComponent(chatId)}`;
}

function turnPath(chatId: string, turnId: string): string {
  return `${chatPath(chatId)}/turns/${encodeURIComponent(turnId)}`;
}

function listen(listeners: Map<string, Set<Listener>>, id: string, listener: Listener) {
  const group = listeners.get(id) ?? new Set();
  group.add(listener);
  listeners.set(id, group);
  return () => {
    group.delete(listener);
    if (!group.size) listeners.delete(id);
  };
}

function pause(attempt: number, signal: AbortSignal): Promise<void> {
  const delay = Math.min(10_000, 500 * 2 ** attempt) * (0.8 + Math.random() * 0.2);
  return new Promise(resolve => {
    if (signal.aborted) return resolve();
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish);
    function finish() {
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
      resolve();
    }
  });
}

class TurnRequestError extends Error {
  constructor(readonly status: number) {
    super(`Chat turn request: HTTP ${status}`);
  }
}

/** One store per signed-in app. Answer frames and sidebar summaries have
 * separate subscriptions, so tokens never invalidate the history list. */
/** The steps of a live answer so far; a resumed answer starts from the paused one's. */
function liveSteps(answer: TurnAnswer): TrajectoryEvent[] {
  return answer.patch.trajectory ?? answer.optimisticAnswer?.trajectory ?? [];
}

export class ChatTurnStore {
  private markers = new Map<string, Marker>();
  private observations = new Map<string, number>();
  private sequences = new Map<string, number>();
  /** Per chat, the turn whose agent question was seen closed: it never reopens on that turn. */
  private closedApprovals = new Map<string, string>();
  private knownChats = new Set<string>();
  private markerListeners = new Map<string, Set<Listener>>();
  private answerListeners = new Map<string, Set<Listener>>();
  private historyListeners = new Set<Listener>();
  private answers = new Map<string, ReadonlyMap<string, TurnAnswer>>();
  private activities = new Map<string, AgentActivity>();
  private resuming = new Map<string, { controller: AbortController; done: Promise<boolean>; choices: string }>();
  private readers = new Map<string, Attachment>();
  private opening = new Map<string, AbortController>();
  private leaving = new Map<string, ReturnType<typeof setTimeout>>();
  /** This tab's sends whose reader ended unseen: the transcript can still hold their temporary messages. */
  private unseen = new Map<string, Attachment>();
  private readRevisions = new Map<string, number>();
  private reading = new Map<string, ReadReceipt>();
  private pendingReadState = new Map<string, PendingReadState>();
  private suppressRead = new Map<string, ReadSuppression>();
  private completed = new Map<string, { answerId: string; revision: number; status: ChatTurnStatus }>();
  private session = new AbortController();

  /** An agent POST still needs its admission after its composer unmounts. */
  admissionSignal(request: AbortSignal) {
    return AbortSignal.any([request, this.session.signal]);
  }

  marker(chatId: string): Marker | undefined {
    return this.pendingReadState.get(chatId)?.preview ?? this.markers.get(chatId);
  }

  chatAnswers(chatId: string): ReadonlyMap<string, TurnAnswer> | undefined {
    return this.answers.get(chatId);
  }

  agentActivity(chatId: string) {
    return this.activities.get(chatId);
  }

  async readAgentMessages(chatId: string, signal?: AbortSignal) {
    const revision = nextChatRead();
    const session = this.session.signal;
    const rows = await fetchChatMessages(chatId, signal);
    signal?.throwIfAborted();
    if (session.aborted) return rows;
    const current = this.activities.get(chatId);
    if (revision > (current?.transcriptRevision ?? 0)) {
      const confirmed = new Map<string, QuestionApproval>();
      for (const row of rows) {
        if (!row.id || !row.toolApprovals) continue;
        for (const approval of row.toolApprovals) {
          confirmed.set(approvalKey(approval), { ...approval, questionId: row.id });
        }
      }
      const pending = current?.pending.filter(a => !confirmed.has(approvalKey(a))) ?? [];
      this.setAgentActivity(chatId, { ...current, transcriptRevision: revision, approvals: [...confirmed.values()], pending });
    }
    return rows;
  }

  updateAgentActivity(chatId: string, approvals: QuestionApproval[], stepLimit?: number | null) {
    const current = this.activities.get(chatId);
    const known = new Set([...(current?.approvals ?? []), ...(current?.pending ?? [])].map(approvalKey));
    const added = approvals.filter(approval => !known.has(approvalKey(approval)));
    const limit = typeof stepLimit === 'number' || current?.stepLimit === undefined ? stepLimit : current.stepLimit;
    if (!added.length && limit === current?.stepLimit) return;
    this.setAgentActivity(chatId, { ...current, approvals: current?.approvals ?? [],
      pending: [...(current?.pending ?? []), ...added].slice(-256), stepLimit: limit });
  }

  private discardPendingApprovals(chatId: string, approvals: QuestionApproval[]) {
    const current = this.activities.get(chatId);
    if (!current || !approvals.length) return;
    const rejected = new Set(approvals);
    this.setAgentActivity(chatId, { ...current, pending: current.pending.filter(a => !rejected.has(a)) });
  }

  private setAgentActivity(chatId: string, activity: AgentActivity) {
    this.activities.set(chatId, activity);
    this.leaveWhenUnseen(chatId);
    this.answerListeners.get(chatId)?.forEach(listener => listener());
  }

  subscribeMarker(chatId: string, listener: Listener) {
    return listen(this.markerListeners, chatId, listener);
  }

  subscribeAnswers(chatId: string, listener: Listener) {
    const unsubscribe = listen(this.answerListeners, chatId, listener);
    clearTimeout(this.leaving.get(chatId));
    this.leaving.delete(chatId);
    const turn = this.markers.get(chatId)?.turn;
    if (turn && turn.status !== 'running') {
      const reader = this.readers.get(turnPath(chatId, turn.id));
      if (reader) this.reconcileSettlement(chatId, turn, reader);
    }
    return () => {
      unsubscribe();
      this.evictAnswers(chatId);
      this.leaveWhenUnseen(chatId);
    };
  }

  /** The turn runs on without a reader: `chat.turn` events keep its marker, and `open` resumes from the snapshot. */
  private leaveWhenUnseen(chatId: string) {
    if (this.answerListeners.has(chatId) || this.leaving.has(chatId)) return;
    this.leaving.set(chatId, setTimeout(() => {
      this.leaving.delete(chatId);
      this.activities.delete(chatId);
      const prefix = `${chatPath(chatId)}/`;
      for (const [lookup, controller] of this.opening) {
        if (!lookup.startsWith(prefix)) continue;
        controller.abort();
        this.opening.delete(lookup);
      }
      for (const [path, attachment] of this.readers) {
        if (!path.startsWith(prefix)) continue;
        attachment.controller.abort();
        this.release(chatId, path, attachment);
      }
    }, LEAVE_MS));
  }

  subscribeHistory(listener: Listener) {
    this.historyListeners.add(listener);
    return () => { this.historyListeners.delete(listener); };
  }

  notificationStreamOpened() {
    this.refreshHistory();
  }

  private refreshHistory() {
    this.historyListeners.forEach(listener => listener());
  }

  receive(event: ChatTurnEvent) {
    const seq = event.seq ?? event.turn?.seq;
    if (!this.observeSequence(event.chatId, seq)) {
      this.closeApproval(event.chatId, seq, event.turn);
      return;
    }
    this.setMarker(event.chatId, event.turn, event.unread, {
      version: nextChatRead(), manualUnread: event.manualUnread ?? false,
      manualUnreadRevision: event.manualUnreadRevision, sequenced: seq !== undefined,
    });
    if (event.turn) {
      const path = turnPath(event.chatId, event.turn.id);
      const reader = this.readers.get(path);
      const unseen = this.unseen.get(path);
      if (event.turn.status !== 'running') {
        if (reader) this.reconcileSettlement(event.chatId, event.turn, reader);
        else if (unseen) this.refreshSettledHistory(unseen);
      }
    }
    if (!this.knownChats.has(event.chatId)) {
      this.knownChats.add(event.chatId);
      this.refreshHistory();
    }
  }

  observeRows(rows: ChatEntry[], version: number) {
    for (const row of rows) {
      this.knownChats.add(row.id);
      const seq = row.seq ?? row.turn?.seq;
      if (!(row.turn || row.unread !== undefined)) continue;
      if (this.observeSequence(row.id, seq)) {
        this.setMarker(row.id, row.turn ?? null, row.unread ?? false, {
          version, manualUnread: row.manualUnread ?? false,
          manualUnreadRevision: row.manualUnreadRevision, sequenced: seq !== undefined,
        });
      } else {
        this.closeApproval(row.id, seq, row.turn);
      }
    }
  }

  /**
   * An agent's open question closes without a sequence step: it expires, or
   * the legacy stream answers it. A same-sequence state of the same turn may
   * therefore drop the question, never raise it again — a delayed earlier
   * state still showing it stays ignored.
   */
  private closeApproval(chatId: string, seq: number | undefined, turn: ChatTurnSummary | null | undefined) {
    const current = this.markers.get(chatId);
    if (seq === undefined || seq !== this.sequences.get(chatId) || !turn || turn.approvalPending) return;
    if (!current?.turn?.approvalPending || current.turn.id !== turn.id) return;
    this.closedApprovals.set(chatId, turn.id);
    this.replaceMarker(chatId, { ...current, turn: { ...current.turn, approvalPending: false } });
  }

  private observeSequence(chatId: string, seq: number | undefined): boolean {
    if (seq === undefined) return true;
    if (seq <= (this.sequences.get(chatId) ?? -1)) return false;
    this.sequences.set(chatId, seq);
    return true;
  }

  private setMarker(chatId: string, turn: ChatTurnSummary | null, unread: boolean, observation?: MarkerObservation) {
    const version = observation?.version;
    const current = this.markers.get(chatId);
    const previousTurn = current?.turn;
    // A late snapshot or row from before the close must not raise it again.
    if (turn?.approvalPending && this.closedApprovals.get(chatId) === turn.id) turn = { ...turn, approvalPending: false };
    const revision = turn?.revision ?? 0;
    const observed = this.observations.get(chatId) ?? 0;
    if (version !== undefined) {
      if (!observation?.sequenced && version < observed && revision <= (previousTurn?.revision ?? 0)) return;
    } else if (previousTurn && previousTurn.id !== turn?.id) {
      // A late stream can finish after a newer turn has already been admitted.
      return;
    }
    if (previousTurn && turn && (revision < previousTurn.revision
      || (previousTurn.id === turn.id && previousTurn.status !== 'running' && turn.status === 'running')
      || (previousTurn.status === 'running' && turn.status !== 'running' && turn.id !== previousTurn.id
        && revision === previousTurn.revision))) return;
    if (version !== undefined) this.observations.set(chatId, Math.max(observed, version));

    const manualUnread = observation?.manualUnread ?? current?.manualUnread ?? false;
    const manualUnreadRevision = observation?.manualUnreadRevision ?? current?.manualUnreadRevision ?? 0;
    if (observation?.manualUnread !== undefined) {
      if (!unread) this.advanceReadRevision(chatId, revision);
      // A manual mark from another tab must survive in an already open chat too.
      if (manualUnread && current && (!current.manualUnread || manualUnreadRevision > current.manualUnreadRevision)
          && revision <= (previousTurn?.revision ?? 0) && !this.pendingReadState.get(chatId)?.unread) {
        this.suppressRead.set(chatId, { revision });
      } else if (!manualUnread && !this.pendingReadState.get(chatId)?.unread) {
        this.suppressRead.delete(chatId);
      }
    } else {
      unread = manualUnread || (unread && revision > (this.readRevisions.get(chatId) ?? 0));
    }
    // Recorded only for an accepted update: a rejected stale state must not close a live question.
    if (turn && previousTurn?.id === turn.id && previousTurn.approvalPending && !turn.approvalPending) {
      this.closedApprovals.set(chatId, turn.id);
    }
    this.replaceMarker(chatId, { turn, unread, manualUnread, manualUnreadRevision });
  }

  private replaceMarker(chatId: string, next: Marker) {
    const current = this.markers.get(chatId);
    const a = current?.turn;
    const b = next.turn;
    if (current && a?.id === b?.id && a?.status === b?.status && a?.reason === b?.reason && a?.revision === b?.revision
        && !!a?.approvalPending === !!b?.approvalPending) {
      if (current.unread === next.unread && current.manualUnread === next.manualUnread
          && current.manualUnreadRevision === next.manualUnreadRevision) return;
      next = { ...next, turn: current.turn };
    }
    this.markers.set(chatId, next);
    const pending = this.pendingReadState.get(chatId);
    if (pending) pending.preview = { ...next, unread: pending.unread, manualUnread: pending.unread, pending: true };
    this.markerListeners.get(chatId)?.forEach(listener => listener());
  }

  /** Selecting a chat permits acknowledgement of an existing manual mark. */
  resumeRead(chatId: string) {
    if (!this.suppressRead.delete(chatId)) return;
    const marker = this.markers.get(chatId);
    if (marker) {
      this.markers.set(chatId, { ...marker });
      this.markerListeners.get(chatId)?.forEach(listener => listener());
    }
  }

  async setUnread(row: ChatEntry, unread: boolean) {
    const chatId = row.id;
    if (this.pendingReadState.has(chatId)) return;
    if (!this.markers.has(chatId)) this.observeRows([row], nextChatRead());
    const previous = this.markers.get(chatId) ?? {
      turn: row.turn ?? null, unread: row.unread ?? false,
      manualUnread: row.manualUnread ?? false, manualUnreadRevision: row.manualUnreadRevision ?? 0,
    };
    const revision = previous.turn?.revision ?? 0;
    const previousSuppression = this.suppressRead.get(chatId);
    const suppression = { revision };
    if (unread) this.suppressRead.set(chatId, suppression);
    const pending: PendingReadState = { unread, preview: { ...previous, unread, manualUnread: unread, pending: true } };
    this.pendingReadState.set(chatId, pending);
    this.markerListeners.get(chatId)?.forEach(listener => listener());
    const signal = this.session.signal;
    try {
      // An acknowledgement already sent must settle before the manual write.
      await this.reading.get(chatId)?.request?.catch(() => undefined);
      if (signal.aborted) return;
      const seq = this.sequences.get(chatId);
      const response = await this.writeReadState(chatId, unread, revision, signal);
      // The response confirms this write. A newer event may already have changed the flag.
      if (!signal.aborted && this.sequences.get(chatId) === seq) {
        if (!unread) {
          this.advanceReadRevision(chatId, revision);
          this.suppressRead.delete(chatId);
        }
        const current = this.markers.get(chatId) ?? previous;
        const manualUnreadRevision = manualRevisionFrom(response, current.manualUnreadRevision);
        this.replaceMarker(chatId, {
          turn: current.turn, unread: unread || (current.turn?.revision ?? 0) > revision,
          manualUnread: unread, manualUnreadRevision,
        });
      }
    } catch (error) {
      if (unread && this.suppressRead.get(chatId) === suppression && !this.markers.get(chatId)?.manualUnread) {
        if (previousSuppression) this.suppressRead.set(chatId, previousSuppression);
        else this.suppressRead.delete(chatId);
      }
      if (!signal.aborted) throw error;
    } finally {
      this.pendingReadState.delete(chatId);
      this.markerListeners.get(chatId)?.forEach(listener => listener());
    }
  }

  private async writeReadState(chatId: string, unread: boolean, revision: number, signal: AbortSignal, manualUnreadRevision?: number) {
    const res = await authFetch(`${chatPath(chatId)}/${unread ? 'unread' : 'read'}`, {
      method: 'POST', signal,
      ...(unread ? {} : {
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ revision, manual_unread_revision: manualUnreadRevision }),
      }),
    });
    if (!res.ok) throw new TurnRequestError(res.status);
    return res;
  }

  private advanceReadRevision(chatId: string, revision: number) {
    this.readRevisions.set(chatId, Math.max(this.readRevisions.get(chatId) ?? 0, revision));
  }

  private publish(chatId: string, answer: TurnAnswer) {
    const previous = this.answers.get(chatId);
    // Keep an older turn only while its post-response frames may still arrive.
    const latest = this.markers.get(chatId)?.turn?.id;
    // The save frame and the completion revision arrive on different streams.
    if (answer.saved && answer.answerId && !answer.revision) {
      const finished = this.readers.get(turnPath(chatId, answer.turnId))?.settlement;
      if (finished?.status === 'finished') {
        this.rememberCompletion(chatId, answer.answerId, finished.revision, finished.status);
        answer = { ...answer, revision: finished.revision, patch: { ...answer.patch, turnStatus: 'finished' } };
      }
    }
    const next = new Map([...(previous ?? [])].filter(([id]) =>
      id === answer.turnId || id === latest || this.readers.has(turnPath(chatId, id)),
    ));
    next.set(answer.turnId, answer);
    this.answers.set(chatId, next);
    this.answerListeners.get(chatId)?.forEach(listener => listener());
  }

  // The notification stream may replace the pause card before admission returns.
  // `steps` are the paused answer's: the resumed answer continues them, so its
  // approved call keeps its row and gets its result there.
  async resume(chatId: string, agentId: string, key: string, choices: AgentResume[], language: string,
    kbId: string | undefined, optimistic: QuestionApproval[], steps: TrajectoryEvent[] | undefined, admitted: () => void) {
    // The same decisions sent again share the pending request's outcome. Other decisions
    // are refused: only the pending ones reach the server (views wait, see resumePending).
    const pending = this.resuming.get(chatId);
    if (pending) {
      if (pending.choices !== JSON.stringify(choices)) throw new Error('resume_pending');
      if (await pending.done) admitted();
      return;
    }
    const controller = new AbortController();
    const done = this.admitResume(chatId, agentId, key, choices, language, kbId, optimistic, steps, controller);
    this.resuming.set(chatId, { controller, done, choices: JSON.stringify(choices) });
    this.notifyAnswers(chatId);
    let admittedTurn: boolean;
    try {
      admittedTurn = await done;
    } finally {
      if (this.resuming.get(chatId)?.controller === controller) {
        this.resuming.delete(chatId);
        this.notifyAnswers(chatId);
      }
    }
    if (admittedTurn) admitted();
  }

  /** Whether a pause of this chat is being resumed: a view that comes back meanwhile takes no other decisions. */
  resumePending(chatId: string) {
    return this.resuming.has(chatId);
  }

  /** The pending resume's outcome: true once its turn is admitted. */
  resumed(chatId: string): Promise<boolean> | undefined {
    return this.resuming.get(chatId)?.done.catch(() => false);
  }

  private notifyAnswers(chatId: string) {
    this.answerListeners.get(chatId)?.forEach(listener => listener());
  }

  private async admitResume(chatId: string, agentId: string, key: string, choices: AgentResume[], language: string,
    kbId: string | undefined, optimistic: QuestionApproval[], steps: TrajectoryEvent[] | undefined, controller: AbortController): Promise<boolean> {
    if (optimistic.length) this.updateAgentActivity(chatId, optimistic);
    try {
      const response = await postAgentTurn(agentId, key, controller.signal,
        { threadId: chatId, messages: [], resume: choices, forwardedProps: { language } }, kbId);
      if (controller.signal.aborted) return false;
      if (!response.ok) throw await httpErrorFrom(response);
      const id = response.headers.get('X-Chat-Turn-Id');
      if (!id || response.headers.get('X-Chat-Id') !== chatId) throw new Error('missing admission');
      const trajectory = steps?.filter(step => step.stage !== 'agent_worked');
      // The resumed answer is in the tree before `admitted` selects its question: selecting
      // it first would show the question without an answer for one render.
      this.accept(chatId, id, response, controller, { answer: { role: 'ai', content: '', ...(trajectory?.length && { trajectory }) } }, true);
      return true;
    } catch (error) {
      this.discardPendingApprovals(chatId, optimistic);
      if (!controller.signal.aborted) throw error;
      return false;
    }
  }

  /** Transfer the POST reader to the signed-in session once admission is known. */
  accept(chatId: string, turnId: string, response: Response, controller: AbortController, optimistic: OptimisticMessages, agui = false) {
    this.knownChats.add(chatId);
    const path = turnPath(chatId, turnId);
    const reader = this.readers.get(path);
    if (reader) {
      reader.optimistic = optimistic;
      const current = this.answers.get(chatId)?.get(turnId);
      if (current) this.publish(chatId, { ...current, optimisticQuestion: optimistic.question, optimisticAnswer: optimistic.answer });
      controller.abort();
      this.refreshHistory();
      if (current?.revision) this.refreshSettledHistory(reader);
      return;
    }
    const attachment: Attachment = { controller, cursor: 0, optimistic, agui };
    this.readers.set(path, attachment);
    const previous = this.markers.get(chatId);
    if (previous?.turn?.id !== turnId) {
      this.setMarker(chatId, { id: turnId, status: 'running', reason: null, revision: previous?.turn?.revision ?? 0 }, previous?.unread ?? false, { version: nextChatRead() });
    }
    this.publish(chatId, {
      turnId, optimisticQuestion: optimistic.question, optimisticAnswer: optimistic.answer,
      patch: { content: '', turnStatus: 'running', turnQueued: response.headers.get('X-Chat-Turn-Queued') === 'true' },
      revision: 0, saved: false,
    });
    this.refreshHistory();
    this.leaveWhenUnseen(chatId);
    void this.run(chatId, turnId, attachment, response).finally(() => this.release(chatId, path, attachment));
  }

  /** Start after the transcript loads, or when another client admits a turn
   * in the chat already on screen. Concurrent callers share the reader. */
  open(chatId: string, turnId?: string, messages?: Message[], includePriorCompletion = false) {
    const lookup = turnId ? turnPath(chatId, turnId) : `${chatPath(chatId)}/turns`;
    if (this.opening.has(lookup) || this.readers.has(lookup)) return;
    const controller = new AbortController();
    const attachment: Attachment = { controller, cursor: 0 };
    this.opening.set(lookup, controller);
    this.leaveWhenUnseen(chatId);
    const version = nextChatRead();
    void (async () => {
      try {
        for (let attempt = 0; !controller.signal.aborted; attempt++) {
          try {
            const snapshots = await this.snapshots(chatId, controller.signal, includePriorCompletion ? undefined : turnId);
            const snapshot = snapshots[0];
            if (!snapshot || controller.signal.aborted) return;
            const previous = snapshots.find(turn => turn.completionRevision > 0);
            if (previous) this.rememberCompletion(chatId, previous.answerMessageId, previous.completionRevision, previous.status);
            const path = turnPath(chatId, snapshot.id);
            if (this.readers.has(path)) return;
            this.readers.set(path, attachment);
            const unseen = this.unseen.get(path);
            this.unseen.delete(path);
            attachment.optimistic ??= unseen?.optimistic;
            attachment.historySettled ??= unseen?.historySettled;
            try {
              await this.applySnapshot(chatId, snapshot, attachment, messages, version);
              if (snapshot.status === 'running' || snapshot.postResponsePending) {
                await this.run(chatId, snapshot.id, attachment);
              }
              return;
            } finally {
              this.release(chatId, path, attachment);
            }
          } catch (error) {
            if (controller.signal.aborted || this.permanent(error)) return;
            await pause(attempt, controller.signal);
          }
        }
      } finally {
        if (this.opening.get(lookup) === controller) this.opening.delete(lookup);
      }
    })();
  }

  private async snapshots(chatId: string, signal: AbortSignal, turnId?: string): Promise<TurnSnapshot[]> {
    const query = turnId ? `?turnId=${encodeURIComponent(turnId)}` : '';
    const res = await authFetch(`${chatPath(chatId)}/turns${query}`, { signal });
    if (!res.ok) throw new TurnRequestError(res.status);
    const rows = await res.json() as TurnSnapshot[];
    signal.throwIfAborted();
    const snapshots = rows.filter(turn => turn.chatId === chatId && (!turnId || turn.id === turnId));
    for (const turn of snapshots) {
      const limit = turn.stateSnapshot?.snapshot?.step_limit_reached?.limit;
      if (limit !== undefined) this.updateAgentActivity(chatId, [], limit);
    }
    return snapshots;
  }

  private async applySnapshot(chatId: string, snapshot: TurnSnapshot, attachment: Attachment, messages?: Message[], version?: number) {
    const { signal } = attachment.controller;
    const rows = messages?.some(m => m.id === snapshot.answerMessageId && m.turnStatus === snapshot.status)
      ? messages : snapshot.stateSnapshot ? await this.readAgentMessages(chatId, signal) : await fetchChatMessages(chatId, signal);
    signal.throwIfAborted();
    const path = getPathToRoot(buildMessageMap(rows), snapshot.answerMessageId);
    const last = path.at(-1);
    const previous = this.answers.get(chatId)?.get(snapshot.id);
    const reconciled = snapshot.status !== 'running' && last?.turnStatus === snapshot.status;
    const files = snapshot.stateSnapshot?.snapshot?.files;
    const patch: Partial<Message> = {
      content: reconciled && rows !== messages ? last.content : unmovedText(snapshot.content, last?.trajectory),
      turnStatus: snapshot.status,
      turnReason: snapshot.reason ?? null,
      turnQueued: snapshot.status === 'running' && snapshot.queued === true,
      turnWorkStartedAt: snapshot.status === 'running' && snapshot.workStartedAt ? Date.parse(snapshot.workStartedAt) || undefined : undefined,
      pluginActivity: undefined,
      // Reset fields from discarded frames when replacing a checkpoint.
      ...savedAnswerMetadata(last), ...(files && { attachments: agentAttachments(files) }), isDeepSearch: last?.isDeepSearch,
    };
    const skippedFrames = snapshot.cursor > attachment.cursor;
    attachment.cursor = snapshot.cursor;
    attachment.agui = Boolean(snapshot.stateSnapshot);
    this.rememberCompletion(chatId, snapshot.answerMessageId, snapshot.completionRevision, snapshot.status);
    const marker = this.markers.get(chatId);
    this.setMarker(chatId, {
      id: snapshot.id, status: snapshot.status, reason: snapshot.reason ?? null,
      revision: snapshot.completionRevision || this.completed.get(chatId)?.revision || marker?.turn?.revision || 0,
      ...(snapshot.approvalPending && { approvalPending: true }),
    }, snapshot.completionRevision > 0 || marker?.unread === true, version === undefined ? undefined : { version });
    this.publish(chatId, {
      ...previous,
      ...(attachment.optimistic && {
        optimisticQuestion: attachment.optimistic.question, optimisticAnswer: attachment.optimistic.answer,
      }),
      runId: snapshot.stateSnapshot?.snapshot?.runId,
      turnId: snapshot.id, questionId: snapshot.questionMessageId, answerId: snapshot.answerMessageId,
      interrupts: snapshot.approvalPending ? snapshot.stateSnapshot?.snapshot?.interrupts : undefined,
      ...(attachment.agui && { contextProgress: {
        compacting: snapshot.status === 'running' && snapshot.stateSnapshot?.snapshot?.contextCompacting === true,
        // A gap can skip the finish event. Refresh the context at the recovered checkpoint.
        refreshKey: skippedFrames && snapshot.status === 'running'
          ? `checkpoint-${snapshot.id}-${snapshot.cursor}` : previous?.contextProgress?.refreshKey,
      } }),
      persistedPath: path, patch, revision: snapshot.completionRevision, saved: snapshot.status !== 'running',
      reconciled,
      stopping: snapshot.status === 'running' && previous?.stopping,
    });
    if (snapshot.completionRevision > 0) this.refreshSettledHistory(attachment);
    if (attachment.settlement && !reconciled) this.reconcileSettlement(chatId, attachment.settlement, attachment);
  }

  private async run(chatId: string, turnId: string, attachment: Attachment, first?: Response) {
    const { signal } = attachment.controller;
    const path = turnPath(chatId, turnId);
    let response = first;
    let plugins = new PluginActivityTracker();
    let tools = new ToolStepTracker();
    // Set on a reattach: the reloaded answer may hold thinking the stream replays.
    let thinking: SeededThinking | undefined;
    // AG-UI POSTs carry the chat and turn IDs in headers, but no admitted
    // frame. Match the optimistic bubbles to the stored IDs at the checkpoint.
    let reload = !!first && !!attachment.agui;
    let previousGap = false;
    const marker = this.markers.get(chatId)?.turn;
    if (marker?.id === turnId && marker.status !== 'running') this.reconcileSettlement(chatId, marker, attachment);
    for (let attempt = 0; !signal.aborted; attempt++) {
      const cursor = attachment.cursor;
      try {
        if (reload) {
          const [snapshot] = await this.snapshots(chatId, signal, turnId);
          if (!snapshot) {
            await response?.body?.cancel();
            return;
          }
          plugins = new PluginActivityTracker();
          tools = new ToolStepTracker();
          await this.applySnapshot(chatId, snapshot, attachment);
          const reattached = this.answers.get(chatId)?.get(turnId);
          thinking = reattached ? new SeededThinking(liveSteps(reattached)) : undefined;
          if (snapshot.status !== 'running' && !snapshot.postResponsePending) {
            await response?.body?.cancel();
            return;
          }
          reload = false;
        }
        const res = response ?? await authFetch(`${path}/stream`, {
          headers: { Accept: 'text/event-stream', 'Last-Event-ID': String(attachment.cursor) },
          signal,
        });
        response = undefined;
        if (!res.ok || !res.body) throw new TurnRequestError(res.status);
        const end = await readTurnStream(res.body, signal, frame => {
          if (frame.event === 'gap') return 'gap';
          if (frame.data === '[DONE]') return 'done';
          let event: Record<string, unknown>;
          try {
            event = JSON.parse(frame.data) as Record<string, unknown>;
          } catch {
            return;
          }
          if (!event || typeof event !== 'object') return;
          let answer = this.answers.get(chatId)?.get(turnId);
          if (!answer) return;
          if (frame.event === 'admitted') {
            if (event.chatId !== chatId || event.turnId !== turnId) return;
            this.publish(chatId, {
              ...answer, questionId: event.questionMessageId as string, answerId: event.answerMessageId as string,
              patch: { ...answer.patch, turnQueued: event.queued === true },
            });
            if (attachment.settlement) this.reconcileSettlement(chatId, attachment.settlement, attachment);
            return;
          }
          if (frame.event === 'queued') {
            this.publish(chatId, { ...answer, patch: { ...answer.patch, turnQueued: event.queued === true } });
            return;
          }
          if (frame.event === 'terminal') {
            const status = event.status as ChatTurnStatus;
            const reason = (event.reason ?? null) as ChatTurnReason | null;
            const revision = event.completionRevision as number;
            this.rememberCompletion(chatId, answer.answerId, revision, status);
            const turn = { id: turnId, status, reason, revision };
            this.setMarker(chatId, turn, true);
            this.publish(chatId, { ...answer, patch: { ...answer.patch, turnStatus: status, turnReason: reason, turnQueued: false }, revision, saved: true, stopping: false });
            this.reconcileSettlement(chatId, turn, attachment);
            return;
          }
          const seq = Number(frame.id);
          // Permission filtering can skip numbers. Only a named gap asks us
          // to discard the local checkpoint and reload.
          if (!Number.isSafeInteger(seq) || seq <= attachment.cursor) return;
          attachment.cursor = seq;
          // Work frames mean the turn started, even if its start event was missed.
          if (answer.patch.turnQueued) {
            answer = { ...answer, patch: { ...answer.patch, turnQueued: false } };
            this.publish(chatId, answer);
          }
          if (attachment.agui) {
            if (event.type === 'RUN_FINISHED' || event.type === 'RUN_ERROR') {
              const outcome = event.outcome as { interrupts?: AgentCheckpoint['interrupts'] } | undefined;
              if (outcome?.interrupts?.length && !answer.reconciled) {
                this.publish(chatId, { ...answer, interrupts: outcome.interrupts });
                this.setMarker(chatId, { id: turnId, status: 'finished', reason: null,
                  revision: this.marker(chatId)?.turn?.revision ?? 0, approvalPending: true }, true);
              }
              reload = true;
              return 'done';
            }
            if (event.type === 'TEXT_MESSAGE_CONTENT' && event.messageId === answer.answerId) {
              this.publish(chatId, applyAnswerFrame(answer, { content: event.delta }));
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.sources.v1') {
              this.publish(chatId, applyAnswerFrame(answer, { sources: event.value }));
            } else if (event.type === 'CUSTOM' && event.name === INTERIM_TEXT_EVENT) {
              if (!answer.reconciled) this.publish(chatId, { ...answer, patch: { ...answer.patch, content: '', trajectory: withNote(liveSteps(answer), answer.patch.content, event.value) } });
            } else if (event.type === 'CUSTOM' && event.name === SUBAGENT_STEP_EVENT && !answer.reconciled) {
              const trajectory = withSubagentStep(liveSteps(answer), event.value);
              if (trajectory) this.publish(chatId, { ...answer, patch: { ...answer.patch, trajectory } });
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.context_compaction_started.v1') {
              this.publish(chatId, { ...answer, contextProgress: { ...answer.contextProgress, compacting: true } });
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.context_compaction_finished.v1') {
              const value = event.value as { compacted?: boolean; id?: string } | null;
              this.publish(chatId, { ...answer, contextProgress: {
                compacting: false, refreshKey: value?.compacted && value.id ? value.id : answer.contextProgress?.refreshKey,
              } });
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.files.v1' && Array.isArray(event.value)) {
              const attachments = agentAttachments(event.value);
              this.publish(chatId, { ...answer, patch: { ...answer.patch, attachments } });
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.step_limit_reached.v1') {
              const limit = (event.value as { limit?: number } | null)?.limit;
              if (typeof limit === 'number') this.updateAgentActivity(chatId, [], limit);
            } else if (event.type === 'CUSTOM' && event.name === 'justrag.tool_approval.v1') {
              const approval = event.value as { toolCallId?: string; tool?: string; automatic?: boolean } | null;
              if (approval?.automatic && approval.toolCallId && approval.tool && answer.questionId && answer.runId) {
                this.updateAgentActivity(chatId, [{ runId: answer.runId, toolCallId: approval.toolCallId, tool: approval.tool, questionId: answer.questionId,
                  approved: true, scope: 'chat', automatic: true }]);
              }
            } else if (typeof event.type === 'string' && event.type.startsWith('TOOL_CALL_') && !answer.reconciled) {
              const pluginActivity = plugins.receive(event);
              // Each tool call is a step at once; the stored answer carries the same steps.
              const called = tools.receive(event, liveSteps(answer));
              if (pluginActivity !== answer.patch.pluginActivity || called) {
                // A named skill becomes a step at once too.
                const steps = called ?? liveSteps(answer);
                const skill = pluginActivity?.kind === 'skill' ? pluginActivity.name : undefined;
                const trajectory = skill && !steps.some(step => !step.parent_call_id && step.stage === 'agent_skill_load' && step.query === skill)
                  ? [...steps, { stage: 'agent_skill_load', query: skill }] : called ?? answer.patch.trajectory;
                this.publish(chatId, { ...answer, patch: { ...answer.patch, pluginActivity, trajectory } });
              }
            } else if (event.type === 'REASONING_MESSAGE_CONTENT') {
              // Each stretch of thinking is a step of its own, between the tool calls (applyAnswerFrame).
              const delta = typeof event.delta === 'string' && thinking ? thinking.receive(event.messageId, event.delta) : event.delta;
              if (delta) this.publish(chatId, applyAnswerFrame(answer, { reasoning: delta }));
            }
            return;
          }
          if (event.turn) return; // the original running frame can be replayed after settlement
          const updated = applyAnswerFrame(answer, event);
          this.publish(chatId, updated);
          if (!answer.answerId && updated.answerId && attachment.settlement) {
            this.reconcileSettlement(chatId, attachment.settlement, attachment);
          }
        });
        if (end === 'done') {
          await attachment.reconciling;
          const answer = this.answers.get(chatId)?.get(turnId);
          if (attachment.agui && (reload || !answer?.reconciled)) {
            // The AG-UI terminal event has no completion revision.
            reload = true;
            continue;
          }
          if (answer?.revision) return;
          reload = true;
        } else if (end === 'gap') {
          reload = true;
          if (!previousGap) {
            previousGap = true;
            continue;
          }
        } else if (!this.answers.get(chatId)?.get(turnId)?.answerId) {
          // The POST attachment ended even before the admission control.
          reload = true;
        }
      } catch (error) {
        void response?.body?.cancel().catch(() => {});
        response = undefined;
        if (this.permanent(error)) return;
      }
      if (attachment.cursor > cursor && !reload) {
        attempt = 0;
        previousGap = false;
      }
      await pause(attempt, signal);
    }
  }

  private permanent(error: unknown) {
    return error instanceof TurnRequestError && [401, 403, 404].includes(error.status);
  }

  private reconcileSettlement(chatId: string, turn: ChatTurnSummary, attachment: Attachment) {
    attachment.settlement = turn;
    this.refreshSettledHistory(attachment);
    const answer = this.answers.get(chatId)?.get(turn.id);
    if (turn.status === 'finished' && answer?.saved && !answer.revision) this.publish(chatId, answer);
    if (!answer?.answerId || answer.reconciled || attachment.reconciling || !this.answerListeners.has(chatId)) return;
    const id = answer.answerId;
    const { signal } = attachment.controller;
    const messages = attachment.agui ? this.readAgentMessages(chatId, signal) : fetchChatMessages(chatId, signal);
    attachment.reconciling = messages.then(rows => {
      if (signal.aborted || this.readers.get(turnPath(chatId, turn.id)) !== attachment) return;
      const saved = rows.find(row => row.id === id && row.turnStatus === turn.status);
      const current = this.answers.get(chatId)?.get(turn.id);
      if (!saved || current?.answerId !== id || current.reconciled) return;
      this.rememberCompletion(chatId, id, turn.revision, turn.status);
      this.publish(chatId, {
        ...current, patch: { ...reconcileAnswerPatch(current.patch, saved),
          ...(attachment.agui && current.patch.attachments && { attachments: current.patch.attachments }) },
        saved: true, revision: turn.revision, stopping: false, reconciled: true,
      });
    }).catch(() => {
      // The terminal control or a later transcript load can reconcile again.
    }).finally(() => { attachment.reconciling = undefined; });
  }

  private refreshSettledHistory(attachment: Attachment) {
    if (!attachment.optimistic || attachment.historySettled) return;
    attachment.historySettled = true;
    this.refreshHistory();
  }

  private release(chatId: string, path: string, attachment: Attachment) {
    if (this.readers.get(path) !== attachment) return;
    this.readers.delete(path);
    if (attachment.optimistic && !this.answerListeners.has(chatId)) this.unseen.set(path, attachment);
    this.evictAnswers(chatId);
  }

  private evictAnswers(chatId: string) {
    const answers = this.answers.get(chatId);
    if (!answers || this.answerListeners.has(chatId)) return;
    const retained = new Map([...answers].filter(([turnId]) => this.readers.has(turnPath(chatId, turnId))));
    if (retained.size) this.answers.set(chatId, retained);
    else this.answers.delete(chatId);
  }

  async cancel(chatId: string, turnId: string) {
    const answer = this.answers.get(chatId)?.get(turnId);
    if (answer?.stopping) return;
    if (answer) this.publish(chatId, { ...answer, stopping: true });
    const signal = this.session.signal;
    try {
      const res = await authFetch(`${turnPath(chatId, turnId)}/cancel`, { method: 'POST', signal });
      if (!res.ok) throw new TurnRequestError(res.status);
      const state = await res.json() as { status: ChatTurnStatus };
      if (state.status !== 'running' && !signal.aborted) this.open(chatId, turnId);
    } catch (error) {
      const current = this.answers.get(chatId)?.get(turnId);
      if (current) this.publish(chatId, { ...current, stopping: false });
      if (!signal.aborted) throw error;
    }
  }

  private rememberCompletion(chatId: string, answerId: string | undefined, revision: number, status: ChatTurnStatus) {
    if (answerId && revision > (this.completed.get(chatId)?.revision ?? 0)) {
      this.completed.set(chatId, { answerId, revision, status });
      const marker = this.markers.get(chatId);
      if (marker?.unread && marker.turn?.revision === revision) {
        this.markers.set(chatId, { ...marker });
        this.markerListeners.get(chatId)?.forEach(listener => listener());
      }
    }
  }

  /** A legacy completion can satisfy a manual mark once its saved answer is shown. */
  legacyAnswerSaved(chatId: string, answerId: string) {
    const suppression = this.suppressRead.get(chatId);
    if (suppression) suppression.legacyAnswerId = answerId;
  }

  revisionShown(chatId: string, messages: Message[]): number | undefined {
    const current = this.markers.get(chatId);
    if (!current?.unread || this.pendingReadState.has(chatId)) return;
    const revision = current.turn?.revision ?? 0;
    const suppressed = this.suppressRead.get(chatId);
    if (suppressed && revision <= suppressed.revision) {
      if (current.manualUnread && suppressed.legacyAnswerId
          && messages.some(message => message.id === suppressed.legacyAnswerId)) return 0;
      return;
    }
    const completed = this.completed.get(chatId);
    if (completed?.revision === revision
      && messages.some(message => message.id === completed.answerId && message.turnStatus === completed.status)) return revision;
    // Opening a manually marked chat clears the flag even if it has no
    // turns or the latest completed answer belongs to a different branch.
    if (!suppressed && (current.manualUnread || !current.turn)) return 0;
  }

  async markRead(chatId: string, revision: number, displayed?: AbortSignal) {
    const manualUnreadRevision = this.markers.get(chatId)?.manualUnreadRevision ?? 0;
    const canRead = () => {
      const marker = this.markers.get(chatId);
      const suppressed = this.suppressRead.get(chatId);
      return !this.pendingReadState.has(chatId) && (marker?.manualUnreadRevision ?? 0) === manualUnreadRevision
        && (revision > (suppressed?.revision ?? -1) || (revision === 0 && !!suppressed?.legacyAnswerId))
        && (marker?.manualUnread || (revision === 0 && marker?.unread && !marker.turn)
          || revision > (this.readRevisions.get(chatId) ?? 0));
    };
    if (displayed?.aborted || !canRead()) return;
    const current = this.reading.get(chatId);
    if (current && !current.controller.signal.aborted && current.revision >= revision
        && current.manualUnreadRevision === manualUnreadRevision) return;
    current?.controller.abort();
    const controller = new AbortController();
    const read: ReadReceipt = { revision, manualUnreadRevision, controller, request: current?.request };
    this.reading.set(chatId, read);
    const { signal } = controller;
    const session = this.session.signal;
    const cancel = () => controller.abort();
    displayed?.addEventListener('abort', cancel);
    try {
      // Before sending a newer receipt, let a prior one finish. Visibility
      // cancels retries, while a receipt for text already shown may commit.
      await current?.request?.catch(() => undefined);
      for (let attempt = 0; !signal.aborted && canRead(); attempt++) {
        try {
          const seq = this.sequences.get(chatId);
          // A matching receipt increments the manual revision only when it clears the flag.
          const expectedManualRevision = manualUnreadRevision + Number(this.markers.get(chatId)?.manualUnread ?? false);
          read.request = this.writeReadState(chatId, false, revision, session, manualUnreadRevision);
          const response = await read.request;
          if (session.aborted) return;
          this.advanceReadRevision(chatId, revision);
          const marker = this.markers.get(chatId);
          if (marker && this.sequences.get(chatId) === seq) {
            const confirmedManualRevision = manualRevisionFrom(response, expectedManualRevision);
            if (confirmedManualRevision === expectedManualRevision) {
              const unread = (marker.turn?.revision ?? 0) > (this.readRevisions.get(chatId) ?? 0);
              this.replaceMarker(chatId, { ...marker, unread, manualUnread: false, manualUnreadRevision: confirmedManualRevision });
            } else {
              this.refreshHistory();
            }
          }
          if (!this.markers.get(chatId)?.manualUnread && !this.pendingReadState.get(chatId)?.unread) this.suppressRead.delete(chatId);
          return;
        } catch (error) {
          if (this.permanent(error)) return;
          await pause(attempt, signal);
        }
      }
    } finally {
      displayed?.removeEventListener('abort', cancel);
      if (this.reading.get(chatId) === read) this.reading.delete(chatId);
    }
  }

  disconnect() {
    this.resuming.forEach(({ controller }) => controller.abort());
    this.resuming.clear();
    this.session.abort();
    this.session = new AbortController();
    this.readers.forEach(({ controller }) => controller.abort());
    this.opening.forEach(controller => controller.abort());
    this.readers.clear();
    this.opening.clear();
    this.leaving.forEach(clearTimeout);
    this.leaving.clear();
    this.activities.clear();
    this.reading.forEach(({ controller }) => controller.abort());
    this.reading.clear();
    this.answers.forEach((_, chatId) => this.evictAnswers(chatId));
  }
}
