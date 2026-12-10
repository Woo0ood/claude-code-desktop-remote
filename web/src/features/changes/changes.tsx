import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { asFailure, failureText } from '../../api/errors';
import type { SlimSession } from '../../api/types';
import { ago } from '../../domain/format';
import { useT, type Key, type T } from '../../i18n';
import { language } from '../../domain/prefs';
import { Button } from '../../ui/button';
import { Collapse } from '../../ui/collapse';
import { Icon } from '../../ui/icon';
import { branchesQuery, changeKey, commitQuery, commitsQuery, fileQuery, repoQuery, summaryQuery, switchBranch, type ChangedFile } from './api';
import { Patch } from './patch';
import { usePullRefresh } from './pull';
import './changes.css';

export function ChangesAvailable({ s, children }: { s: SlimSession; children: ReactNode }) {
  const repo = useQuery(repoQuery(s.id));
  return repo.data?.repo ? children : null;
}

const STATUS: Record<string, Key> = {
  added: 'chg.added', deleted: 'chg.deleted', removed: 'chg.deleted',
  renamed: 'chg.renamed', modified: 'chg.modified', copied: 'chg.copied',
};
const ERRORS: Record<string, Key> = {
  CHG_RUNNING: 'chg.running', CHG_NO_REPO: 'chg.noRepo', CHG_UNTRUSTED: 'chg.untrusted',
  CHG_OFF_COMPUTER: 'chg.offComputer',
  CHG_READ_FAILED: 'chg.readFailed', CHG_FILE_GONE: 'chg.fileGone', CHG_BRANCH_GONE: 'chg.branchGone', CHG_BRANCH_MOVED: 'chg.branchMoved',
  CHG_DIRTY: 'chg.dirty', CHG_CHECK_FAILED: 'chg.checkFailed', CHG_BRANCH_ELSEWHERE: 'chg.elsewhere',
  CHG_CONFLICT: 'chg.conflict', CHG_FOLDER_MOVED: 'chg.folderMoved', CHG_SWITCH_UNKNOWN: 'chg.switchUnknown',
  CHG_SWITCH_REFUSED: 'chg.refused',
};
const REFUSALS: Record<string, Key> = {
  uncommitted_changes: 'chg.dirty', uncommitted_changes_unarchived_session: 'chg.dirty',
  untracked_in_the_way: 'chg.conflict', submodule_in_the_way: 'chg.conflict',
  branch_elsewhere: 'chg.elsewhere', branch_missing: 'chg.branchGone', session_working: 'chg.running',
  git_busy: 'chg.gitBusy', operation_in_progress: 'chg.gitBusy', untrusted: 'chg.untrusted',
  no_press: 'chg.onComputer', switch_timed_out: 'chg.switchUnknown', check_failed: 'chg.checkFailed',
  session_off_this_computer: 'chg.offComputer',
};

function problem(error: unknown, t: T): string {
  const f = asFailure(error), reason = f.data?.reason;
  const key = f.code === 'CHG_SWITCH_REFUSED' && typeof reason === 'string' && Object.hasOwn(REFUSALS, reason)
    ? REFUSALS[reason] : f.code && Object.hasOwn(ERRORS, f.code) ? ERRORS[f.code] : undefined;
  return key ? t(key) : failureText(f, t);
}

function ReadState({ error, retry }: { error: unknown; retry: () => void }) {
  const t = useT();
  return error ? <div className="chg-problem">
    <p className="err" role="alert">{problem(error, t)}</p>
    <Button onClick={retry}>{t('ui.retry')}</Button>
  </div> : <p className="hint" role="status">{t('log.loading')}</p>;
}

function Counts({ additions, deletions, partial }: { additions: number; deletions: number; partial?: boolean }) {
  const t = useT(), lang = language(), add = additions.toLocaleString(lang), del = deletions.toLocaleString(lang);
  return <span className="chg-counts num">
    {partial && <span className="dim">{t('chg.atLeast')}</span>}
    <span className="chg-add"><span aria-hidden="true">+{add}</span><span className="vh">{t(additions === 1 ? 'chg.addition' : 'chg.additions', { n: add })}</span></span>
    <span className="chg-del"><span aria-hidden="true">−{del}</span><span className="vh">{t(deletions === 1 ? 'chg.deletion' : 'chg.deletions', { n: del })}</span></span>
  </span>;
}

type FileListEntry = ChangedFile & { patch?: string };
type FileDetail = (file: FileListEntry) => ReactNode;
const FILE_LIMIT = 200;

const FileRow = memo(function FileRow({ file, expanded, toggle, detail }: {
  file: FileListEntry; expanded: boolean; toggle: (path: string) => void; detail: FileDetail;
}) {
  const t = useT(), split = file.path.lastIndexOf('/') + 1;
  const status = file.conflicted ? 'chg.conflicted' : Object.hasOwn(STATUS, file.status) ? STATUS[file.status]! : 'chg.unknownStatus';
  return <li>
    <button type="button" className="ln" aria-expanded={expanded} onClick={() => toggle(file.path)}>
      <span className="grow chg-path">
        <span className="dim">{file.path.slice(0, split)}</span><strong>{file.path.slice(split)}</strong>
        <small>{t(status)}{file.prev && <span className="chg-prev">{t('chg.previous', { path: file.prev })}</span>}</small>
      </span>
      <Counts {...file} />
      <Icon name="cv" small />
    </button>
    <Collapse open={expanded}>{() => <div className="chg-detail">{detail(file)}</div>}</Collapse>
  </li>;
});

export const FileList = memo(function FileList({ files, detail }: { files: FileListEntry[]; detail: FileDetail }) {
  const t = useT(), [opened, setOpened] = useState<string | null>(null), [shown, setShown] = useState(FILE_LIMIT);
  const toggle = useCallback((path: string) => setOpened(open => open === path ? null : path), []);
  const rows = useMemo(() => files.slice(0, shown).map(file =>
    <FileRow key={file.path} file={file} expanded={file.path === opened} toggle={toggle} detail={detail} />
  ), [files, opened, shown, toggle, detail]);
  return <>
    <ul className="gl chg-list" aria-label={t('chg.files')}>{rows}</ul>
    {shown < files.length && <button type="button" className="more" onClick={() => setShown(n => n + FILE_LIMIT)}>
      {t('group.more', { n: Math.min(FILE_LIMIT, files.length - shown) })}
    </button>}
  </>;
});

function WorkingDiff({ id, file }: { id: string; file: ChangedFile }) {
  const q = useQuery(fileQuery(id, file));
  return q.data && !q.isError ? <Patch {...q.data} renamed={!!file.prev} /> : <ReadState error={q.error} retry={() => void q.refetch()} />;
}

function CommitDetail({ id, sha }: { id: string; sha: string }) {
  const t = useT(), q = useQuery(commitQuery(id, sha));
  const withheld = q.data?.patchesWithheld;
  const detail = useCallback<FileDetail>(file => <Patch patch={file.patch} withheld={withheld} renamed={!!file.prev} />, [withheld]);
  if (!q.data || q.isError) return <ReadState error={q.error} retry={() => void q.refetch()} />;
  const { files } = q.data;
  return files.length ? <FileList files={files} detail={detail} />
    : <p className="hint">{t('chg.noCommitFiles')}</p>;
}

function Commits({ id }: { id: string }) {
  const t = useT(), q = useQuery(commitsQuery(id)), [open, setOpen] = useState<string | null>(null);
  return <section aria-label={t('chg.commits')}>
    <h2>{t('chg.commits')}</h2>
    {!q.data || q.isError ? <ReadState error={q.error} retry={() => void q.refetch()} />
      : q.data.commits.length ? <ul className="gl chg-list" aria-label={t('chg.commits')}>
        {q.data.commits.map(c => {
          const expanded = open === c.sha;
          return <li key={c.sha}>
            <button type="button" className="ln" aria-expanded={expanded} onClick={() => setOpen(expanded ? null : c.sha)}>
              <span className="grow chg-path"><strong>{c.subject}</strong>
                <small className="chg-commit-meta">
                  <span className="mono">{c.shortSha}</span>
                  <span>{ago(c.date * 1000, t)}</span>
                </small>
              </span><Icon name="cv" small />
            </button>
            <Collapse open={expanded}><div className="chg-detail chg-commit-diff"><CommitDetail key={c.sha} id={id} sha={c.sha} /></div></Collapse>
          </li>;
        })}
      </ul> : <p className="hint">{t('chg.noCommits')}</p>}
  </section>;
}

function Branches({ id, running, current }: { id: string; running: boolean; current: string }) {
  const t = useT(), qc = useQueryClient(), [open, setOpen] = useState(false), [pick, setPick] = useState<{ branch: string; tip: string } | null>(null);
  const [switched, setSwitched] = useState<string | null>(null);
  const cancel = useRef<HTMLButtonElement>(null), branchButton = useRef<HTMLButtonElement>(null);
  useEffect(() => { if (pick) cancel.current?.focus(); }, [pick]);
  const branches = useQuery({ ...branchesQuery(id), enabled: open });
  const mutation = useMutation({
    mutationFn: ({ branch, tip }: NonNullable<typeof pick>) => switchBranch(id, branch, tip),
    onSuccess: ({ branch }) => { setPick(null); setOpen(false); setSwitched(branch); },
    onError: error => { if (asFailure(error).code === 'CHG_BRANCH_MOVED') setPick(null); },
    onSettled: () => qc.invalidateQueries({ queryKey: changeKey(id) }),
  });
  useEffect(() => { if (switched && !mutation.isPending) branchButton.current?.focus(); }, [switched, mutation.isPending]);
  const paths = mutation.error && asFailure(mutation.error).data?.paths;
  const dirty = Array.isArray(paths) ? paths.filter((p): p is string => typeof p === 'string') : [];
  return <>
    <div className="gl chg-branch">
      <button type="button" className="ln" aria-expanded={open} ref={branchButton} disabled={mutation.isPending} onClick={() => {
        setOpen(!open); setPick(null); setSwitched(null); mutation.reset();
      }}><span>{t('chg.branch')}</span>{' '}<strong className="grow one">{current || t('chg.detached')}</strong><Icon name="cv" small /></button>
      {open && <div className="chg-branch-body">
        {running && <p className="hint" role="status">{t('chg.running')}</p>}
        {pick && <div className="chg-confirm" role="group" aria-label={t('chg.confirmTitle')}>
          <p>{t('chg.confirm', { branch: pick.branch })} <code title={pick.tip}>{pick.tip.slice(0, 8)}</code></p>
          <div className="chg-actions">
            <Button ref={cancel} disabled={mutation.isPending} onClick={() => { setPick(null); mutation.reset(); branchButton.current?.focus(); }}>{t('ui.cancel')}</Button>
            <Button kind="primary" busy={mutation.isPending} disabled={running || pick.branch === current}
              onClick={() => { if (!running && pick.branch !== current && !mutation.isPending) mutation.mutate(pick); }}>{t('chg.switch')}</Button>
          </div>
        </div>}
        {mutation.error && <div className="chg-problem">
          <p className="err" role="alert">{problem(mutation.error, t)}</p>
          {dirty.length > 0 && <ul className="chg-dirty-files" aria-label={t('chg.uncommittedFiles')}>{dirty.map(path => <li key={path}>{path}</li>)}</ul>}
        </div>}
        {!branches.data || branches.isError ? <ReadState error={branches.error} retry={() => void branches.refetch()} />
          : branches.data.branches.length ? <ul className="chg-list" aria-label={t('chg.localBranches')}>
            {branches.data.branches.map(branch => <li key={branch}>
              <button type="button" className="ln" disabled={branch === current || running || mutation.isPending || !branches.data?.tips?.[branch]} aria-current={branch === current ? 'true' : undefined}
                onClick={() => {
                  const tip = branches.data?.tips?.[branch];
                  if (tip) setPick({ branch, tip });
                  mutation.reset();
                }}>
                <span className="grow chg-path">{branch}</span>{branch === current && <Icon name="ok" small />}
              </button>
            </li>)}
          </ul> : <p className="hint">{t('chg.noBranches')}</p>}
      </div>}
    </div>
    {switched && <p className="hint" role="status">{t('chg.switched', { branch: switched })}</p>}
  </>;
}

export function ChangesPane({ s }: { s: SlimSession }) {
  return <Changes key={s.id} id={s.id} running={s.running || s.awaiting} />;
}

const Changes = memo(function Changes({ id, running }: { id: string; running: boolean }) {
  const t = useT(), qc = useQueryClient(), summary = useQuery(summaryQuery(id));
  const ref = useRef<HTMLElement>(null), wasRunning = useRef(running);
  const refresh = useCallback(() => { void qc.invalidateQueries({ queryKey: changeKey(id) }); }, [qc, id]);
  const detail = useCallback<FileDetail>(file => <WorkingDiff id={id} file={file} />, [id]);
  usePullRefresh(ref, refresh);
  useEffect(() => {
    if (wasRunning.current && !running) refresh();
    wasRunning.current = running;
  }, [running, refresh]);
  const d = summary.data;
  return <section className="chg" aria-label={t('chg.title')} ref={ref}>
    {!d || summary.isError ? <ReadState error={summary.error} retry={refresh} />
      : !d.repo ? <p role="status">{t('chg.noRepo')}</p> : <>
        <Branches id={id} running={running} current={d.branch} />
        <div className="chg-summary">
          <div>
            <p className="dim">{d.base ? t('chg.base', { branch: d.base }) : t('chg.noBase')}</p>
            <p><strong>{t(d.totals.files === 1 ? 'chg.fileCountOne' : 'chg.fileCount', { n: d.totals.files.toLocaleString(language()) })}</strong><Counts {...d.totals} /></p>
            <p className="dim">{d.uncommitted === null ? t('chg.uncommittedUnknown') : t(d.uncommitted === 1 ? 'chg.uncommittedOne' : 'chg.uncommitted', { n: d.uncommitted.toLocaleString(language()) })}</p>
          </div>
          <Button onClick={refresh} busy={summary.isFetching}>{t(summary.isFetching ? 'chg.refreshing' : 'chg.refresh')}</Button>
        </div>
        <section aria-label={t('chg.files')}>
          <h2>{t('chg.files')}</h2>
          {d.files.length ? <FileList files={d.files} detail={detail} /> : <p className="hint">{t('chg.empty')}</p>}
          {d.truncated > 0 && <p className="hint">{t('chg.truncated', { n: d.truncated.toLocaleString(language()) })}</p>}
        </section>
        <Commits id={id} />
      </>}
  </section>;
});
