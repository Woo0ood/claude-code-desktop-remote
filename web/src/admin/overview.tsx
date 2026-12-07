import { useQuery } from '@tanstack/react-query';
import { ago } from '../domain/format';
import { useT, type T } from '../i18n';
import { copyText } from '../ui/copy';
import { Button } from '../ui/button';
import { toast } from '../ui/toast';
import { keys, read, type Overview, type Sessions } from './api';
import { Card, PageHead, useOverview } from './shell';

function uptime(seconds: number, t: T): string {
  const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60);
  if (h >= 24) return t('admin.uptime.days', { d: Math.floor(h / 24), h: h % 24 });
  if (h > 0) return t('admin.uptime.hours', { h, m });
  return t('admin.uptime.minutes', { m: Math.max(m, 0) });
}

function Health({ o }: { o: Overview }) {
  const t = useT();
  const ok = o.claude.connected;
  const phone = o.publicUrl || 'http://' + o.phoneAddr;
  return <Card className="health">
    <div className="health-row">
      <span className={'pulse' + (ok ? '' : ' warn')} aria-hidden="true"><i /></span>
      <div className="grow">
        <b>{t(ok ? 'admin.health.ok' : 'admin.health.down')}</b>
        <small>{ok
          ? t('admin.health.okHint', { online: o.devices.online })
          : t('admin.health.downHint')}</small>
      </div>
      <Button onClick={() => void copyText(phone).then(done => toast.show({ text: done ? t('copy.done') : t('copy.failed') }))}>
        {t('admin.health.copy')}
      </Button>
    </div>
    <div className="tiles">
      <div className="tile">
        <small>{t('admin.tile.claude')}</small>
        <b>{o.claude.version || '—'}</b>
        {ok && <span className={'pill' + (o.claude.known ? '' : ' warn')}>{t(o.claude.known ? 'admin.tile.known' : 'admin.tile.unknown')}</span>}
        {!ok && <span className="pill warn">{t('admin.link.off')}</span>}
      </div>
      <div className="tile">
        <small>{t('admin.tile.port')}</small>
        <b className="mono">{o.claude.port}</b>
        <span><a href="#/settings">{t('admin.tile.portHint')}</a></span>
      </div>
      <div className="tile">
        <small>ccdr</small>
        <b>{o.version}</b>
        <span>{t('admin.tile.uptime', { time: uptime(o.uptimeSeconds, t) })}</span>
      </div>
      <div className="tile">
        <small>{t('admin.tile.phone')}</small>
        <b className="mono">{o.phoneAddr}</b>
        <span className="one">{o.publicUrl || t('admin.tile.noPublic')}</span>
      </div>
    </div>
  </Card>;
}

function Activity() {
  const t = useT();
  const sessions = useQuery({ queryKey: keys.sessions, queryFn: read<Sessions>('/sessions'), refetchInterval: 5000 });
  const data = sessions.data;
  return <Card title={t('admin.activity.title')}
    aside={data && t('admin.activity.summary', { running: data.running, awaiting: data.awaiting })}>
    {sessions.isError && !data && <p className="card-note" role="alert">{t('admin.activity.failed')}</p>}
    {data && data.folders.length === 0 && <p className="card-note">{t('admin.activity.empty')}</p>}
    {data?.folders.map(f => <div className="row" key={f.scratch ? '#scratch' : f.cwd}>
      <span className="folder-glyph" aria-hidden="true">{f.scratch ? '✎' : '▤'}</span>
      <div className="grow">
        <b>{f.scratch ? t('admin.activity.scratch') : f.name}</b>
        <small className="one">{f.scratch ? t('admin.activity.scratchHint') : f.cwd}
          {f.lastActivityAt > 0 && <> · {t('admin.activity.last', { when: ago(f.lastActivityAt, t) })}</>}</small>
      </div>
      <div className="pills">
        {f.awaiting > 0 && <span className="pill warn">{t('admin.activity.awaiting', { count: f.awaiting })}</span>}
        {f.running > 0 && <span className="pill">{t('admin.activity.running', { count: f.running })}</span>}
        {f.awaiting === 0 && f.running === 0 && <span className="pill dim">{t('admin.activity.idle', { count: f.count })}</span>}
      </div>
    </div>)}
  </Card>;
}

export function OverviewPage() {
  const t = useT();
  const overview = useOverview();
  return <>
    <PageHead title={t('admin.nav.overview')} hint={t('admin.overview.hint')} />
    {overview.isError && !overview.data && <p role="alert">{t('admin.overview.failed')}</p>}
    {overview.data && <Health o={overview.data} />}
    <Activity />
  </>;
}
