import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { call } from '../../api/http';
import { language } from '../../domain/prefs';
import { useT, type Key } from '../../i18n';
import { Button } from '../../ui/button';
import { Switch } from '../../ui/controls';
import { Icon } from '../../ui/icon';
import { SheetPage } from '../../ui/page';
import './schedule.css';

type Run = {
  at: number;
  sessionId: string | null;
  summary: string | null;
  result: 'running' | 'failed' | 'stopped' | 'waiting' | 'skipped' | 'missed' | 'unknown';
};
type Task = {
  id: string;
  name: string;
  prompt: string | null;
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
const RESULT: Record<Run['result'], Key> = {
  running: 'schedule.result.running', failed: 'schedule.result.failed', stopped: 'schedule.result.stopped',
  waiting: 'schedule.result.waiting', skipped: 'schedule.result.skipped', missed: 'schedule.result.missed',
  unknown: 'schedule.result.unknown',
};

function RunTime({ at }: { at: number }) {
  const date = new Date(at);
  return <time dateTime={date.toISOString()}>{date.toLocaleString(language(), { dateStyle: 'medium', timeStyle: 'short' })}</time>;
}

function TaskRow({ task }: { task: Task }) {
  const t = useT(), client = useQueryClient(), details = useId();
  const [open, setOpen] = useState(false), last = task.runs[0];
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
  const action = t(task.enabled ? 'schedule.pause' : 'schedule.resume', { name: task.name });
  return (
    <li className="schedule-task">
      <div className="schedule-row">
        <button className="ln schedule-summary" type="button" aria-expanded={open} aria-controls={details} onClick={() => setOpen(!open)}>
          <span className="grow">
            <b>{task.name}</b>
            {task.prompt && !open && <small className="one">{task.prompt}</small>}
            <small>{task.enabled && task.nextAt !== null ? <>{t('schedule.next')} <RunTime at={task.nextAt} /></>
              : t(task.enabled ? 'schedule.noNext' : 'schedule.paused')}</small>
            <small className="one">{last ? <>{t('schedule.last')} <RunTime at={last.at} /> · {last.result === 'unknown' && last.summary ? last.summary : t(RESULT[last.result])}</>
              : t(task.historyUnavailable ? 'schedule.historyError' : 'schedule.noRuns')}</small>
          </span>
          <Icon name={open ? 'dn' : 'cv'} small />
        </button>
        {task.canChange && <div className="schedule-switch">
          <Switch on={task.enabled} label={action} disabled={change.isPending} onChange={enabled => change.mutate(enabled)} />
          <span aria-hidden="true">{t(task.enabled ? 'schedule.pauseShort' : 'schedule.resumeShort')}</span>
        </div>}
      </div>
      {change.isError && <p className="err schedule-error" role="alert">{t('schedule.changeError')}</p>}
      <div className="schedule-detail" id={details} hidden={!open}>
        {!task.canChange && <p className="hint">{t('schedule.manageOnComputer')}</p>}
        <h3>{t('schedule.prompt')}</h3>
        <p className="scr">{task.prompt ?? t('schedule.noPrompt')}</p>
        <h3>{t('schedule.timing')}</h3>
        <p>{task.schedule || (task.fireAt !== null ? <RunTime at={task.fireAt} /> : t('schedule.noTiming'))}</p>
        <h3>{t('schedule.recent')}</h3>
        {task.runs.length > 0 && <ul role="list">
          {task.runs.map((run, i) => <li key={i}>
            <RunTime at={run.at} /> {(run.result !== 'unknown' || !run.summary) && <span className="dim">{t(RESULT[run.result])}</span>}
            {run.sessionId && <Link className="bt sm" aria-label={t('schedule.openRunAt', { at: new Date(run.at).toLocaleString(language()) })} to={`/s/${encodeURIComponent(run.sessionId)}`}>{t('schedule.openRun')}</Link>}
            {run.summary && <span className="schedule-result dim">{run.summary}</span>}
          </li>)}
        </ul>}
        {task.historyUnavailable && <p className="hint">{t('schedule.historyError')}</p>}
        {!task.runs.length && !task.historyUnavailable && <p className="hint">{t('schedule.noRuns')}</p>}
      </div>
    </li>
  );
}

export function SchedulePage() {
  const t = useT();
  const query = useQuery({ queryKey: KEY, queryFn: ({ signal }) => call<Schedule>(PATH, { signal }), retry: false });
  if (query.isPending) return <p className="hint" role="status">{t('schedule.loading')}</p>;
  return (
    <>
      {query.isError && <div className="fd">
        <p className="err" role="status">{t('schedule.readError')}</p>
        <Button small onClick={() => void query.refetch()} disabled={query.isFetching}>{t('ui.retry')}</Button>
      </div>}
      {!!query.data?.tasks?.length && <ul className="gl schedule-list" role="list" aria-label={t('schedule.title')}>
        {query.data.tasks.map(task => <TaskRow key={task.id} task={task} />)}
      </ul>}
      {!query.isError && !query.data?.tasks?.length && <p className="hint">{t('schedule.empty')}</p>}
    </>
  );
}

/** Scheduled tasks as a page of their own, opened from the session list. */
export function ScheduledTasks() {
  const t = useT();
  return <SheetPage title={t('schedule.title')}><div className="sc"><div className="pg"><SchedulePage /></div></div></SheetPage>;
}
