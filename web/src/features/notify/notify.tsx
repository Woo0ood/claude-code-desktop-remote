import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';
import { useT } from '../../i18n';
import { useBoot } from '../../shell';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { Switch } from '../../ui/controls';
import { pushState, unavailable, updatePush } from './push';
import './notify.css';

const CONFIG = '/api/notify-config';
const choices = { enabled: 'notify.enabled', awaiting: 'notify.awaiting', done: 'notify.done' } as const;
const reasons = { insecure: 'notify.insecure', install: 'notify.install', unsupported: 'notify.unsupported', denied: 'notify.denied' } as const;
const errors = { permission: 'notify.permission', worker: 'notify.worker', key: 'notify.key', subscribe: 'notify.subscribe',
  unsubscribe: 'notify.unsubscribe', storage: 'notify.storage', account: 'notify.account' } as const;
type Event = keyof typeof choices;
type Config = { notifications: Partial<Record<Event, boolean>> };

export function Notify() {
  const t = useT(), q = useQueryClient(), boot = useBoot(), push = pushState();
  const reason = unavailable(), cannotManage = reason || push.error === 'account';
  const { busy, run } = useAct();
  const [feedback, setFeedback] = useState<'notify.testSent' | 'notify.testFailed' | 'notify.saveFailed'>();
  const config = useQuery({
    queryKey: [CONFIG], enabled: push.on && !reason,
    queryFn: ({ signal }) => call<Config>(CONFIG, { signal }),
  });

  const change = (event: Event, on: boolean) => void run(async () => {
    setFeedback(undefined);
    const next = await call<Config>(CONFIG, { body: { [event]: on } });
    q.setQueryData([CONFIG], next);
  }, () => { setFeedback('notify.saveFailed'); return true; });

  const test = () => void run(async () => {
    setFeedback(undefined);
    await call('/api/push/test', { body: {} });
    setFeedback('notify.testSent');
  }, () => { setFeedback('notify.testFailed'); return true; });
  const sent = feedback === 'notify.testSent';

  const title = t(cannotManage ? 'notify.unavailable' : push.busy && !push.on ? 'notify.checking' : push.on ? 'notify.on' : 'notify.off');
  const detail = reason ? t(reasons[reason]) : push.on ? t('notify.testAll') : !cannotManage ? t('notify.why') : undefined;
  const turnOn = () => { if (boot.isError) void boot.refetch(); else void updatePush('on', boot.data?.vapid); };

  // One row like the other settings: what the state is, why, and the one action on the right.
  return (
    <div className="notifications">
      <div className="fd"><div className="h" role="status">
        <div>{title}{detail && <small>{detail}</small>}</div>
        {!cannotManage && (push.on
          ? <div className="row-acts">
              <Button small disabled={busy || push.busy} onClick={test}>{t('notify.test')}</Button>
              <Button small disabled={busy || push.busy} onClick={() => { setFeedback(undefined); void updatePush('off'); }}>{t('notify.turnOff')}</Button>
            </div>
          : <Button small kind="primary" busy={push.busy} disabled={boot.isPending} onClick={turnOn}>{t(boot.isError ? 'ui.retry' : 'notify.turnOn')}</Button>)}
      </div></div>
      {!reason && boot.isError && <p className="err foot" role="alert">{t('notify.key')}</p>}
      {!reason && push.error && <p className="err foot" role="alert">{t(errors[push.error])}</p>}
      {!reason && push.on && feedback && <p className={sent ? 'hint foot' : 'err foot'} role={sent ? 'status' : 'alert'}>{t(feedback)}</p>}
      {!reason && push.on && <>
        {config.isPending && <p className="hint foot" role="status">{t('notify.reading')}</p>}
        {config.isError && <div className="fd"><div className="h"><div className="err-text">{t('notify.readFailed')}</div>
          <Button small busy={config.isFetching} onClick={() => void config.refetch()}>{t('ui.retry')}</Button></div></div>}
        {config.data && <>
          <div className="gl" role="group" aria-label={t('notify.events')}>
            {(Object.keys(choices) as Event[]).map(event => (
              <div className="ln" key={event}>
                <span className="grow">{t(choices[event])}</span>
                <Switch label={t(choices[event])} on={config.data.notifications[event] !== false} disabled={busy || push.busy} onChange={on => change(event, on)} />
              </div>
            ))}
          </div>
          <p className="hint foot">{t('notify.shared')}</p>
        </>}
      </>}
    </div>
  );
}
