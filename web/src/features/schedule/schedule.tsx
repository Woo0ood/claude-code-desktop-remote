import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { call } from '../../api/http';
import { language } from '../../domain/prefs';
import { useT, type Key } from '../../i18n';
import { Button } from '../../ui/button';
import { Switch } from '../../ui/controls';
import { Collapse } from '../../ui/collapse';
import { Icon } from '../../ui/icon';
import { SheetPage } from '../../ui/page';
import './schedule.css';

type Result = 'running' | 'failed' | 'stopped' | 'waiting' | 'skipped' | 'missed' | 'unknown';
type Run = { at: number; sessionId: string | null; summary: string | null; result: Result };
type Task = {
  id: string;
  source?: 'code' | 'cowork';
  name: string;
  description?: string | null;
  prompt: string | null;
  cwd?: string | null;
  schedule: string | null;
  fireAt: number | null;
  nextAt: number | null;
  enabled: boolean;
  canChange: boolean;
  historyUnavailable: boolean;
  runs: Run[];
};
type Schedule = { tasks: Task[] };
const PATH = '/api/ext/schedule';
const KEY = ['schedule'] as const;
const RESULT: Record<Exclude<Result, 'unknown'>, Key> = {
  running: 'schedule.result.running', failed: 'schedule.result.failed', stopped: 'schedule.result.stopped',
  waiting: 'schedule.result.waiting', skipped: 'schedule.result.skipped', missed: 'schedule.result.missed',
};

/** "Today 03:01", "Tomorrow 03:01", or a short date with the time. */
function When({ at }: { at: number }) {
  const t = useT(), date = new Date(at), lang = language();
  const time = date.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
  const day = (offset: number) => { const d = new Date(); d.setDate(d.getDate() + offset); return d.toDateString(); };
  const text = date.toDateString() === day(0) ? t('schedule.today', { time })
    : date.toDateString() === day(1) ? t('schedule.tomorrow', { time })
    : date.toDateString() === day(-1) ? t('schedule.yesterday', { time })
    : date.toLocaleString(lang, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  return <time dateTime={date.toISOString()}>{text}</time>;
}

function Status({ result }: { result: Result }) {
  const t = useT();
  return result === 'unknown' ? null : <span className={'sched-chip ' + result}>{t(RESULT[result])}</span>;
}

function TaskRow({ task }: { task: Task }) {
  const t = useT(), client = useQueryClient(), details = useId();
  const [open, setOpen] = useState(false);
  const last = task.runs[0];
  const change = useMutation({
    networkMode: 'always',
    mutationFn: (enabled: boolean) => call<{ id: string; enabled: boolean }>(PATH + '/status', { body: { id: task.id, enabled } }),
    onSuccess: async ({ id, enabled }) => {
      await client.cancelQueries({ queryKey: KEY });
      client.setQueryData<Schedule>(KEY, current => current && ({
        tasks: current.tasks.map(item => item.id === id ? { ...item, enabled } : item),
      }));
    },
    onSettled: () => client.invalidateQueries({ queryKey: KEY }),
  });

  return (
    <li className={task.enabled ? 'sched-task' : 'sched-task off'}>
      <div className="sched-row">
        <button className="sched-sum" type="button" aria-expanded={open} aria-controls={details} onClick={() => setOpen(!open)}>
          <span className="sched-name">
            <b>{task.name}</b>
            {task.source === 'cowork' && <span className="sched-tag">Cowork</span>}
          </span>
          <span className="sched-meta">
            {task.enabled
              ? task.nextAt !== null ? <>{t('schedule.next')} <When at={task.nextAt} /></> : t('schedule.noNext')
              : <span className="sched-tag">{t('schedule.paused')}</span>}
            {last && <>
              {task.enabled && <span className="sched-dot" aria-hidden="true">·</span>}
              {t('schedule.last')} <When at={last.at} /> <Status result={last.result} />
            </>}
          </span>
        </button>
        <Icon name="cv" small />
        {task.canChange && <Switch on={task.enabled} label={t(task.enabled ? 'schedule.pause' : 'schedule.resume', { name: task.name })}
          disabled={change.isPending} onChange={enabled => change.mutate(enabled)} />}
      </div>
      {change.isError && <p className="err sched-err" role="alert">{t('schedule.changeError')}</p>}
      <Collapse open={open} keep id={details}><div className="sched-detail">
        {task.description && <p className="sched-desc">{task.description}</p>}
        {!task.canChange && <p className="hint">{t('schedule.manageOnComputer')}</p>}
        <dl className="sched-facts">
          <dt>{t('schedule.timing')}</dt>
          <dd>{task.schedule || (task.fireAt !== null ? <When at={task.fireAt} /> : t('schedule.noTiming'))}</dd>
          {task.cwd && <><dt>{t('schedule.cwd')}</dt><dd className="mono path" title={task.cwd}><span dir="ltr">{task.cwd}</span></dd></>}
        </dl>
        <h3>{t('schedule.prompt')}</h3>
        {task.prompt ? <pre className="sched-prompt">{task.prompt}</pre> : <p className="hint">{t('schedule.noPrompt')}</p>}
        <h3>{t('schedule.recent')}</h3>
        {task.runs.length > 0 && <ul className="sched-runs" role="list">
          {task.runs.map((run, i) => <li key={i}>
            <span className="sched-run-main">
              <span className="sched-run-head"><When at={run.at} /><Status result={run.result} /></span>
              {run.summary && <span className="sched-run-sum">{run.summary}</span>}
            </span>
            {run.sessionId && <Link className="bt sm" to={`/s/${encodeURIComponent(run.sessionId)}`}
              aria-label={t('schedule.openRunAt', { at: new Date(run.at).toLocaleString(language()) })}>{t('schedule.openRun')}</Link>}
          </li>)}
        </ul>}
        {task.historyUnavailable && <p className="hint">{t('schedule.historyError')}</p>}
        {!task.runs.length && !task.historyUnavailable && <p className="hint">{t('schedule.noRuns')}</p>}
      </div></Collapse>
    </li>
  );
}

export function SchedulePage() {
  const t = useT();
  const query = useQuery({ queryKey: KEY, queryFn: ({ signal }) => call<Schedule>(PATH, { signal }), retry: false });
  const tasks = [...(query.data?.tasks ?? [])].sort((a, b) =>
    Number(b.enabled) - Number(a.enabled) || (a.nextAt ?? Infinity) - (b.nextAt ?? Infinity));

  if (query.isPending) return <div className="fd"><div className="h"><span className="dim" role="status">{t('schedule.loading')}</span></div></div>;
  if (query.isError) return <div className="fd"><div className="h">
    <div className="err-text" role="alert">{t('schedule.readError')}</div>
    <Button small busy={query.isFetching} onClick={() => void query.refetch()}>{t('ui.retry')}</Button>
  </div></div>;
  if (!tasks.length) return <div className="sched-empty">
    <span className="sched-empty-icon"><Icon name="clock" /></span>
    <b>{t('schedule.emptyTitle')}</b>
    <p>{t('schedule.empty')}</p>
  </div>;
  return <>
    <ul className="gl sched-list" role="list" aria-label={t('schedule.title')}>
      {tasks.map(task => <TaskRow key={task.id} task={task} />)}
    </ul>
    <p className="hint foot">{t('schedule.foot')}</p>
  </>;
}

/** Scheduled tasks as a page of their own, opened from the session list. */
export function ScheduledTasks() {
  const t = useT();
  return <SheetPage title={t('schedule.title')}><div className="sc"><div className="pg"><SchedulePage /></div></div></SheetPage>;
}
