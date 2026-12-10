import { useContext, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { asFailure } from '../../api/errors';
import { call } from '../../api/http';
import { CLIBackend, useT } from '../../i18n';
import { Button } from '../../ui/button';
import { Elapsed } from '../../ui/elapsed';
import { Collapse } from '../../ui/collapse';
import { Icon } from '../../ui/icon';
import './tasks.css';

type Task = { id: string; description: string | null; status: 'running'; started: number | null; ended: null };
type Output = { output: string; truncated: boolean };
const POLL_MS = 2000;
const taskListKey = (id: string) => ['tasks', id];
const tasksPath = (id: string) => '/api/ext/tasks?id=' + encodeURIComponent(id);

export function useTasks(id: string, poll = false) {
  return useQuery({
    queryKey: taskListKey(id),
    queryFn: ({ signal }) => call<{ tasks: Task[] }>(tasksPath(id), { signal }),
    refetchInterval: poll ? q => q.state.data?.tasks?.length ? POLL_MS : 10000 : false,
    ...(poll ? { refetchOnWindowFocus: true } : {}),
  });
}

function TaskOutput({ id, task, running }: { id: string; task: string; running: boolean }) {
  const t = useT(), box = useRef<HTMLPreElement>(null), follow = useRef(true);
  const r = useQuery({
    queryKey: ['task-output', id, task],
    queryFn: ({ signal }) => call<Output>('/api/ext/tasks/output?' + new URLSearchParams({ id, task }), { signal }),
    refetchInterval: running ? POLL_MS : false,
    refetchOnWindowFocus: running,
    refetchOnReconnect: running,
    staleTime: running ? 0 : Infinity,
  });
  const output = r.data?.output;
  useLayoutEffect(() => {
    if (box.current && follow.current) box.current.scrollTop = box.current.scrollHeight;
  }, [output]);
  return <>
    {r.isPending && <p className="hint" role="status">{t('tasks.outputLoading')}</p>}
    {r.isError && <div className="tasks-feedback">
      <p className="err" role="alert">{t('tasks.outputError')}</p>
      <Button small onClick={() => void r.refetch()}>{t('ui.retry')}</Button>
    </div>}
    {r.data?.truncated && <p className="hint">{t('tasks.outputTail')}</p>}
    {output && <pre className="so" tabIndex={0} role="region" aria-label={t('tasks.output')} ref={box}
      onScroll={e => {
        const b = e.currentTarget;
        follow.current = b.scrollHeight - b.clientHeight - b.scrollTop <= 2;
      }}>{output}</pre>}
    {r.isSuccess && !output && <p className="hint">{t('tasks.outputEmpty')}</p>}
  </>;
}

function TaskRow({ id, task, running, open, toggle }: { id: string; task: Task; running: boolean; open: boolean; toggle: () => void }) {
  const t = useT(), q = useQueryClient(), outputId = useId(), [confirm, setConfirm] = useState(false);
  const [firstSeen] = useState(Date.now), cli = useContext(CLIBackend);
  const row = useRef<HTMLButtonElement>(null), cancel = useRef<HTMLButtonElement>(null), stopButton = useRef<HTMLButtonElement>(null);
  const name = task.description || t('tasks.unnamed', { id: task.id });
  const stop = useMutation({
    mutationFn: () => call('/api/ext/tasks/stop', { body: { id, task: task.id } }),
    onSettled: () => q.invalidateQueries({ queryKey: taskListKey(id), exact: true }),
  });
  useEffect(() => { if (confirm && running) cancel.current?.focus(); }, [confirm, running]);
  const closeConfirm = () => { setConfirm(false); stopButton.current?.focus(); };
  const stopError = stop.isError && asFailure(stop.error).code;
  return <li>
    <div className="tasks-row">
      <button className="ln grow" type="button" aria-expanded={open} aria-controls={outputId} onClick={toggle} ref={row}>
        <span className="grow">
          <span className="tasks-command mono one" title={name}>{name}</span>
          <small>{t(running ? 'tasks.running' : 'tasks.ended')}{running && <> · {t(cli ? 'tasks.about' : 'tasks.observed')} <Elapsed since={cli ? task.started ?? firstSeen : firstSeen} /></>}</small>
        </span>
        <Icon name="cv" small />
      </button>
      {running && <Button kind="danger" small ref={stopButton} busy={stop.isPending}
        aria-label={t('tasks.stopNamed', { name })} aria-expanded={confirm} onClick={() => setConfirm(true)}>{t('tasks.stop')}</Button>}
    </div>
    {confirm && running && <div className="tasks-detail" role="group" aria-label={t('tasks.confirm', { name })}>
      <p>{t('tasks.confirm', { name })}</p>
      <div className="ac">
        <Button ref={cancel} onClick={closeConfirm}>{t('ui.cancel')}</Button>
        <Button kind="danger" onClick={() => { setConfirm(false); row.current?.focus(); stop.mutate(); }}>{t('tasks.confirmStop')}</Button>
      </div>
    </div>}
    {stop.isPending && <p className="hint tasks-detail" role="status">{t('tasks.stopping')}</p>}
    {stop.isSuccess && <p className="hint tasks-detail" role="status">{t(running ? 'tasks.requestedRunning' : 'tasks.requested')}</p>}
    {stop.isError && <p className="err tasks-detail" role="alert">{t(stopError === 'TASK_GONE' ? 'tasks.gone' : 'tasks.stopError')}</p>}
    <Collapse open={open} keep id={outputId}><div className="tasks-detail"><TaskOutput id={id} task={task.id} running={running} /></div></Collapse>
  </li>;
}

export function TasksPane({ s }: { s: { id: string } }) {
  const t = useT(), r = useTasks(s.id), [open, setOpen] = useState<string | null>(null);
  const [seen, setSeen] = useState<Task[]>([]);
  const active = r.data?.tasks;
  useEffect(() => {
    if (active?.length) setSeen(old => {
      const ids = new Set(active.map(task => task.id));
      return [...active, ...old.filter(task => !ids.has(task.id))];
    });
  }, [active]);
  const liveIds = new Set(active?.map(task => task.id));
  const rows = [...(active ?? []), ...seen.filter(task => !liveIds.has(task.id))];
  return <section className="tasks-pane" aria-label={t('tasks.title')}>
    {r.isPending && <p className="hint" role="status">{t('tasks.loading')}</p>}
    {r.isError && <div className="tasks-feedback">
      <p className="err" role="alert">{t('tasks.error')}</p>
      <Button small onClick={() => void r.refetch()}>{t('ui.retry')}</Button>
    </div>}
    {r.isSuccess && rows.length === 0 && <p className="hint">{t('tasks.empty')}</p>}
    {rows.length > 0 && <ul className="gl tasks-list" role="list" aria-label={t('tasks.title')}>
      {rows.map(task => <TaskRow key={task.id} id={s.id} task={task} running={liveIds.has(task.id)}
        open={open === task.id} toggle={() => setOpen(open === task.id ? null : task.id)} />)}
    </ul>}
  </section>;
}
