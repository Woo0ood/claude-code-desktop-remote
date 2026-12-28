// What the server sends. Field names follow mobile/index.js (slimSession, finishSend, uiJobWith), mobile/sessions.js
// (messages) and mobile/ext/live.js.
export type PermissionMode = 'default' | 'acceptEdits' | 'plan' | 'bypassPermissions' | 'dontAsk' | 'auto';
export type SlimSession = {
  id: string; title: string; cwd: string | null; folder: string | null; model: string | null; effort: string | null;
  project?: string | null; projectName?: string | null; scratch?: boolean;
  dot: string | null; group: string | null; running: boolean; awaiting: boolean; unread: boolean; archived: boolean;
  at: number; createdAt?: number; turns?: number; stalled: boolean; quietFor: number; bgJobs?: number; bgWhat?: string;
  processCrashed?: boolean;
  permissionMode?: PermissionMode | null;
  parent?: { id: string; kind: 'fork' | 'side_session' | 'suggested_task' } | null;
  parentTitle?: string;
  sideChat?: boolean;
};
export type Question = { header?: string; question: string; multiSelect?: boolean; options?: { label: string; description?: string; preview?: string }[] };
/** `direct`: Claude takes the answer itself; nothing has to be pressed in its window. */
export type PendingQuestion = { id: string; questions: Question[]; direct?: boolean };
export type Approval = { toolId: string; tool: string; text: string; truncated: boolean; risk: string | null; openCalls: number; direct?: boolean; always?: string | null;
  kind?: 'command' | 'tool' | 'access' | 'plan' | 'network' | 'form' | 'computer'; allow?: boolean; reason?: string };
export type PlanItem = { text: string; status: 'pending' | 'in_progress' | 'completed' };
export type Pr = { number: number; repo: string; url: string; state: string; branch?: string };
/** A task Claude suggested. `fork`: it needs this conversation, which only the desktop app can hand over. */
export type Chip = { id: string; title: string; about: string; prompt: string; worktree: boolean; fork: boolean };
export type Artifact = { url: string; title: string; updatedAt: number };
export type Loop = { id: string; prompt: string; cron: string; schedule: string; nextRunAt: number; recurring: boolean };
/** Whether a message this session sent to another session arrived and was read. */
export type Receipt = { toolUseId: string; delivery: string; readAt: number };
export type Extras = { plan: PlanItem[]; prs: Pr[]; chips: Chip[]; permissionMode?: PermissionMode | null;
  /** Claude Desktop's banners: a side session that never started, a CLI session not yet resumed here. */
  retryStart?: boolean; importUnconfirmed?: boolean; error?: string;
  artifacts?: Artifact[]; loops?: Loop[]; receipts?: Receipt[] };
export type StepDetail = { name: string; input: Record<string, unknown>; output: string; cut: boolean; error: boolean; done: boolean; patch: { oldStart: number; newStart: number; lines: string[] }[] | null; images?: number; row?: string };
export type LiveRow = {
  phase: 'run' | 'compacting' | 'approval' | 'question' | 'offer' | 'dialog' | 'waiting'; startedAt: number | null; outTokens: number; ctxTokens: number | null;
  step: { tool: string; meta: string } | null; approval: Approval | null; question: PendingQuestion | null; ask?: string | null; onComputer?: boolean;
  /** Claude asks whether this task should start in its own session; the turn waits for the answer. */
  offer?: Offer | null;
  /** One of Claude Code's own questions: a refused message, auto mode's safety check or a folder to trust. */
  dialog?: Dialog | null;
};
export type Dialog =
  | { kind: 'refusal'; id: string; originalModel: string; fallbackModel: string; category: string }
  | { kind: 'autoMode'; id: string; title: string; paragraphs: string[]; helpUrl: string; gatewayHost: string }
  | { kind: 'trust'; id: string; directory: string; sources: string[] };
export type Offer = { taskId: string; title: string };
export type Live = { ok: true; at: number; pcIdle: boolean; rows: Record<string, LiveRow> };
export type NextBox = { ask: string; recap: string; actions: { label: string; action: string | null }[] };
export type ToolUse = { id: string | null; name: string; input: string; done?: boolean; label?: { done: string; running: string; meta?: string }; files?: string[]; caption?: string; box?: NextBox; title?: string };
export type Message = {
  role: string; ts: string | null; text?: string; images?: number; row?: string; queued?: boolean; midTurn?: boolean; tools?: ToolUse[]; thinking?: string;
  usage?: { in: number; out: number }; error?: boolean; name?: string | null; kind?: string; msgId?: string | null;
  ask?: { id: string | null; questions: Question[] }; pairs?: unknown[]; dismissed?: boolean; forTools?: string[]; uuid?: string;
  toolResults?: { id: string; text: string; error: boolean }[];
};
export type Transcript = { messages: Message[]; startByte: number | null; hasMore: boolean; pendingQuestion?: PendingQuestion | null; compacting?: number | null };
export type SessionDetail = { ok: true; meta: SlimSession; transcript: Transcript };
export type Blocker = { text: string; hash?: string; buttons?: string[] };
export type DesktopState = { state: string; title?: string; auto?: boolean };
export type SessionPage = { ok: true; total: number; nextOffset: number | null; sessions: SlimSession[]; blocker: Blocker | null; desktop: DesktopState; cdp: boolean; build: string };
export type SendResult = { jobId: string; id: string; ok: boolean; cmid: string | null; error: string | null; delivery: string | null; confirmed: boolean; outboxId: string | null; held?: boolean };
export type UiResult = { jobId: string; op: string; ok: boolean; error: string | null } & Record<string, unknown>;
export type PcOutboxItem = { id: string; session: string; text: string; at: number; state: string; held: boolean; accepted: boolean; notDelivered: boolean };
export type StreamEvents = {
  sessions: { sessions?: SlimSession[]; delta?: boolean; order?: string[]; rows?: SlimSession[] };
  messages: { id: string; messages: Message[]; startByte: number | null; hasMore: boolean; pendingQuestion: PendingQuestion | null; meta: SlimSession | null; compacting?: number | null };
  sendresult: SendResult; uiresult: UiResult; outbox: unknown; alert: { kind: string; id?: string; title?: string; body?: string }; ping: unknown;
};
