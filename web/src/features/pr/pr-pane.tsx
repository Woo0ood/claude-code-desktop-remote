import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, useState, type FormEvent } from 'react';
import { asFailure, type Failure } from '../../api/errors';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { useT, type Key } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { Sheet } from '../../ui/sheet';
import { Markdown } from '../session/markdown';
import type { PrAction, PrCheck, PrComment, PrResult, PullRequest } from './api';
import './pr.css';

const prStates = { draft: 'pr.draft', open: 'pr.open', merged: 'pr.merged', closed: 'pr.closed' } as const;
const reviewStates = { APPROVED: 'pr.approved', CHANGES_REQUESTED: 'pr.changesRequested', REVIEW_REQUIRED: 'pr.reviewRequired' } as const;
type CheckStatus = 'failed' | 'passed' | 'pending' | 'skipped' | 'unknown';
const checkBuckets: Record<string, CheckStatus> = {
  fail: 'failed', cancel: 'failed', pass: 'passed', pending: 'pending', skipping: 'skipped',
};
const checkStates: Record<string, CheckStatus> = {
  FAILURE: 'failed', ERROR: 'failed', CANCELLED: 'failed', TIMED_OUT: 'failed', ACTION_REQUIRED: 'failed',
  STARTUP_FAILURE: 'failed', STALE: 'failed', SUCCESS: 'passed', COMPLETED: 'unknown',
  PENDING: 'pending', IN_PROGRESS: 'pending', QUEUED: 'pending', REQUESTED: 'pending', WAITING: 'pending',
  NEUTRAL: 'skipped', SKIPPED: 'skipped',
};
const known = <V,>(map: Record<string, V>, key: string): V | undefined => Object.hasOwn(map, key) ? map[key] : undefined;
const checkStatus = (check: PrCheck) => known(checkBuckets, check.bucket.toLowerCase()) ?? known(checkStates, check.state.toUpperCase()) ?? 'unknown';
const checkOrder: CheckStatus[] = ['failed', 'passed', 'pending', 'skipped', 'unknown'];
const checkCopy = {
  failed: { label: 'pr.check.failed', count: 'pr.count.failed' },
  passed: { label: 'pr.check.passed', count: 'pr.count.passed' },
  pending: { label: 'pr.check.pending', count: 'pr.count.pending' },
  skipped: { label: 'pr.check.skipped', count: 'pr.count.skipped' },
  unknown: { label: 'pr.check.unknown', count: 'pr.count.unknown' },
} as const;

const errors: Record<string, Key> = {
  HEAD_MOVED: 'pr.headMoved', PR_AUTH: 'pr.auth', PR_RATE_LIMIT: 'pr.rateLimit', PR_HOST: 'pr.host',
  PR_TARGET_CHANGED: 'pr.targetChanged', PR_REFRESH_NEEDED: 'pr.refreshNeeded', PR_READ_FAILED: 'pr.readFailed',
  PR_WRITE_UNCONFIRMED: 'pr.writeUnconfirmed', NO_SUCH_SESSION: 'pr.sessionGone',
};
const problem = (failure: Failure, fallback: Key) =>
  known(errors, failure.code ?? '') ?? (failure.kind === 'timeout' && fallback === 'pr.writeFailed' ? 'pr.writeUnconfirmed' : fallback);

function Checks({ pr }: { pr: PullRequest }) {
  const t = useT(), label = useId();
  const checks = pr.checks.map(check => ({ ...check, status: checkStatus(check) }));
  const summary = checkOrder.flatMap(status => {
    const n = checks.filter(check => check.status === status).length;
    return n ? [t(checkCopy[status].count, { n })] : [];
  });
  return (
    <section aria-labelledby={label}>
      <h3 id={label}>{t('pr.checks')}</h3>
      {summary.length ? <p className="pr-summary">{summary.join(t('pr.separator'))}</p> : <p className="hint">{t('pr.noChecks')}</p>}
      {pr.checksTruncated && <p className="hint">{t('pr.checksTruncated')}</p>}
      {checks.length > 0 && (
        <ul className="gl pr-list" role="list" aria-labelledby={label}>
          {checks.sort((a, b) => checkOrder.indexOf(a.status) - checkOrder.indexOf(b.status)).map((check, index) => {
            const row = <><span className="grow">{check.name}</span><span className={`pr-check-state ${check.status}`}>{t(checkCopy[check.status].label)}</span></>;
            return <li key={index}>{check.url ? <a className="ln" href={check.url} target="_blank" rel="noopener noreferrer">{row}</a> : <div className="ln">{row}</div>}</li>;
          })}
        </ul>
      )}
    </section>
  );
}

type Write = (action: PrAction, data: Record<string, unknown>, done?: () => void) => void;

function Thread({ comments, threadId, busy, blocked, write }: {
  comments: PrComment[]; threadId: number; busy: boolean; blocked: boolean; write: Write;
}) {
  const t = useT(), field = useId(), [body, setBody] = useState('');
  const root = comments.find(c => c.id === threadId) ?? comments[0]!;
  const ordered = [root, ...comments.filter(comment => comment !== root)];
  const resolved = comments.some(comment => comment.resolved);
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (body.trim() && !busy && !blocked) write('reply', { commentId: root.id, body }, () => setBody(''));
  };
  return (
    <li className="pr-thread">
      {(root.path || resolved) && <div className="pr-thread-top">
        {root.path && <span className="mono">{root.path}{root.line == null ? '' : ':' + root.line}</span>}
        {resolved && <span className="pr-badge">{t('pr.resolved')}</span>}
      </div>}
      <ul className="pr-comments" role="list">
        {ordered.map(comment => <li key={comment.id}><b>{comment.author}</b><div className="tx"><Markdown text={comment.body} /></div></li>)}
      </ul>
      <form onSubmit={submit}>
        <label htmlFor={field}>{t('pr.replyLabel', { author: root.author })}</label>
        <textarea id={field} className="tf" rows={2} value={body} onChange={e => setBody(e.target.value)} disabled={busy || blocked} />
        <div className="ac">
          <Button type="submit" disabled={busy || blocked || !body.trim()}>{t('pr.postReply')}</Button>
          {!resolved && <Button disabled={busy || blocked} onClick={() => write('resolve', { commentId: root.id })}>{t('pr.resolve')}</Button>}
        </div>
      </form>
    </li>
  );
}

function Review({ pr, busy, blocked, write }: { pr: PullRequest; busy: boolean; blocked: boolean; write: Write }) {
  const t = useT(), label = useId();
  const byThread = new Map<number, PrComment[]>();
  for (const comment of pr.comments) {
    const list = byThread.get(comment.threadId);
    if (list) list.push(comment);
    else byThread.set(comment.threadId, [comment]);
  }
  return (
    <section aria-labelledby={label}>
      <h3 id={label}>{t('pr.review')}</h3>
      <p className="pr-summary">{t(known(reviewStates, pr.review ?? '') ?? 'pr.noDecision')}</p>
      {byThread.size ? <ul className="gl pr-list" role="list" aria-labelledby={label}>
        {[...byThread].map(([threadId, comments]) => <Thread key={threadId} {...{ comments, threadId, busy, blocked, write }} />)}
      </ul> : <p className="hint">{t('pr.noComments')}</p>}
    </section>
  );
}

const mergeStates = new Set(['CLEAN', 'HAS_HOOKS', 'UNSTABLE']);
function mergeBlock(pr: PullRequest, rejectedHead: string | null, auto = false): Key | null {
  if (pr.state === 'draft') return 'pr.draftBlock';
  if (pr.state !== 'open') return 'pr.endedBlock';
  if (pr.queued) return 'pr.queued';
  if (pr.checks.some(check => checkStatus(check) === 'failed')) return 'pr.failedBlock';
  if (!pr.headSha) return 'pr.missingHead';
  if (pr.headSha === rejectedHead) return 'pr.headMoved';
  if (pr.mergeable !== 'MERGEABLE') return 'pr.mergeBlock';
  if (auto && pr.autoMergeAllowed === false) return 'pr.autoUnavailable';
  if (pr.mergeState && !mergeStates.has(pr.mergeState) && !(auto && pr.mergeState === 'BLOCKED')) {
    return pr.mergeState === 'BLOCKED' ? 'pr.needsRequirements' : 'pr.mergeBlock';
  }
  return null;
}

type Confirmation = { action: 'merge' | 'automerge'; headSha: string; base: string; url: string };

function PrDetails({ id, pr, refresh, stale }: {
  id: string; pr: PullRequest; refresh: () => Promise<unknown>; stale: boolean;
}) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct();
  const [confirm, setConfirm] = useState<Confirmation | null>(null), [notice, setNotice] = useState<Key | null>(null);
  const [error, setError] = useState<Key | null>(null), [rejectedHead, setRejectedHead] = useState<string | null>(null);
  const [acceptedMerge, setAcceptedMerge] = useState<string | null>(null);
  const active = pr.state === 'open' || pr.state === 'draft';
  const writeBlock = stale ? 'pr.staleBlock' : !pr.canWrite ? 'pr.host' : null;
  const headBlock = pr.headSha ? null : 'pr.missingHead';
  const blocked = busy || !!writeBlock || !!headBlock;
  const mergeWhy = writeBlock ?? (acceptedMerge === pr.headSha && acceptedMerge ? 'pr.mergeAccepted' : mergeBlock(pr, rejectedHead));
  const autoWhy = writeBlock ?? (pr.autoMerge ? null : mergeBlock(pr, rejectedHead, true));

  const write: Write = (action, data, done) => {
    if (action === 'ready' || action === 'reply' || action === 'resolve') {
      if (!pr.headSha) return;
      data = { ...data, headSha: pr.headSha };
    }
    void run(async () => {
      setError(null);
      setNotice(null);
      const r = await call<{ queued: boolean }>('/api/ext/pr/' + action + '?' + new URLSearchParams({ pr: pr.url }), {
        body: { id, number: pr.number, ...data },
      });
      if (action === 'merge' && typeof data.headSha === 'string') setAcceptedMerge(data.headSha);
      if (action === 'merge' || action === 'automerge') setConfirm(null);
      if (r.queued) setNotice('pr.queued');
      else if (action === 'merge') setNotice('pr.mergeAccepted');
      else if (action === 'reply') setNotice('pr.replyPosted');
      else if (action === 'resolve') setNotice('pr.threadResolved');
      else if (action === 'ready') setNotice(data.ready ? 'pr.readyDone' : 'pr.draftDone');
      else setNotice(data.on ? 'pr.autoOnDone' : 'pr.autoOffDone');
      done?.();
      await Promise.all([refresh(), q.invalidateQueries({ queryKey: ['extras', id] })]);
    }, f => {
      if (f.code === 'HEAD_MOVED') {
        if (typeof data.headSha === 'string') setRejectedHead(data.headSha);
        void refresh();
      }
      setError(problem(f, 'pr.writeFailed'));
      setConfirm(null);
      return true;
    });
  };

  const start = (action: Confirmation['action']) => {
    if (pr.headSha) setConfirm({ action, headSha: pr.headSha, base: pr.base, url: pr.url });
  };
  const changed = confirm && (confirm.headSha !== pr.headSha || confirm.base !== pr.base || confirm.url !== pr.url);
  const confirmWhy = changed ? 'pr.confirmChanged' : confirm?.action === 'merge' ? mergeWhy : autoWhy;
  const finish = () => {
    if (!confirm || confirmWhy) return;
    if (confirm.action === 'merge') write('merge', { method: 'squash', headSha: confirm.headSha });
    else write('automerge', { on: true, headSha: confirm.headSha });
  };
  return (
    <div className="pr-pane">
      <header className="pr-header">
        <div className="pr-meta">
          <span className="dim">{pr.repo} #{pr.number}</span>
          <span className={`pr-badge ${known(prStates, pr.state) ? pr.state : ''}`}>{t(known(prStates, pr.state) ?? 'pr.unknownState')}</span>
        </div>
        <h2>{pr.title}</h2>
        <div className="pr-meta mono"><span>{t('pr.branches', { branch: pr.branch, base: pr.base })}</span>{pr.headSha && <span title={pr.headSha}>{pr.headSha.slice(0, 8)}</span>}</div>
        <div className="pr-meta">
          <span>{t(pr.files.count === 1 ? 'pr.oneFile' : 'pr.files', { n: pr.files.count })}</span>
          <span className="pr-added" aria-hidden="true">+{pr.files.additions}</span>
          <span className="pr-removed" aria-hidden="true">−{pr.files.deletions}</span>
          <span className="vh">{t('pr.added', { n: pr.files.additions })}{t('pr.separator')}{t('pr.removed', { n: pr.files.deletions })}</span>
        </div>
        <a className="pr-out" href={pr.url} target="_blank" rel="noopener noreferrer">{t('pr.github')}</a>
      </header>
      <Checks pr={pr} />
      <Review pr={pr} busy={busy} blocked={!!writeBlock || !!headBlock} write={write} />
      <section className="pr-actions" aria-label={t('pr.actions')}>
        {active && <>
          <div className="ac">
            <Button disabled={blocked} onClick={() => write('ready', { ready: pr.state === 'draft' })}>{t(pr.state === 'draft' ? 'pr.ready' : 'pr.draftAction')}</Button>
            <Button kind="primary" disabled={busy || !!mergeWhy} onClick={() => start('merge')}>{t('pr.merge')}</Button>
            <Button disabled={busy || !!autoWhy} onClick={() => pr.autoMerge ? write('automerge', { on: false }) : start('automerge')}>{t(pr.autoMerge ? 'pr.autoOff' : 'pr.autoOn')}</Button>
          </div>
          {mergeWhy && <p className="hint">{t(mergeWhy)}</p>}
          {autoWhy && autoWhy !== mergeWhy && <p className="hint">{t(autoWhy)}</p>}
        </>}
        {!active && writeBlock && <p className="hint">{t(writeBlock)}</p>}
        {busy && <p className="hint" role="status">{t('pr.saving')}</p>}
        {error && <p className="err" role="alert">{t(error)}</p>}
        {notice && <p className="hint" role="status">{t(notice)}</p>}
      </section>
      <Sheet open={!!confirm} title={t(confirm?.action === 'automerge' ? 'pr.autoConfirmTitle' : 'pr.mergeConfirmTitle')} onClose={() => { if (!busy) setConfirm(null); }}>
        {confirm && <div className="pr-confirm">
          <p>{t(confirm.action === 'merge' ? 'pr.mergeWarning' : 'pr.autoWarning', { base: confirm.base })}</p>
          {confirmWhy && <p className="hint" role="status">{t(confirmWhy)}</p>}
          <div className="ac">
            <Button disabled={busy} onClick={() => setConfirm(null)}>{t('ui.cancel')}</Button>
            <Button kind="danger" busy={busy} disabled={!!confirmWhy} onClick={finish}>{t(confirm.action === 'merge' ? 'pr.confirmSquash' : 'pr.autoOn')}</Button>
          </div>
        </div>}
      </Sheet>
    </div>
  );
}

export function PrPane({ s, arg: selected }: { s: SlimSession; arg?: string }) {
  const t = useT();
  const query = new URLSearchParams({ id: s.id });
  if (selected) query.set('pr', selected);
  const pr = useQuery({
    queryKey: ['pr', s.id, selected], refetchInterval: 30000, refetchIntervalInBackground: true,
    queryFn: ({ signal }) => call<PrResult>('/api/ext/pr?' + query, { signal }),
  });
  return (
    <>
      {pr.isPending && <p className="hint" role="status">{t('pr.loading')}</p>}
      {pr.isError && <div className="pr-load-error">
        <p className="err" role="alert">{t(problem(asFailure(pr.error), 'pr.readFailed'))}</p>
        <Button small busy={pr.isFetching} onClick={() => void pr.refetch()}>{t('ui.retry')}</Button>
      </div>}
      {pr.data?.number == null
        ? pr.isSuccess && <p className="hint">{t('pr.empty')}</p>
        : <PrDetails key={pr.data.url} id={s.id} pr={pr.data} refresh={pr.refetch} stale={pr.isError} />}
    </>
  );
}
