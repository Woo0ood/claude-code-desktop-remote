import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ago } from '../domain/format';
import { useT, type T } from '../i18n';
import { copyText } from '../ui/copy';
import { toast } from '../ui/toast';
import { keys, read, type Overview, type Sessions } from './api';
import { backendLabels, missingCLIText } from './backend';
import { useOverview } from './shell';
import { Ic, PageHead, Problem, Section, Skeleton } from './ui';

const shown = 5;

function uptime(seconds: number, t: T): string {
  const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60);
  if (h >= 24) return t('admin.uptime.days', { d: Math.floor(h / 24), h: h % 24 });
  if (h > 0) return t('admin.uptime.hours', { h, m });
  return t('admin.uptime.minutes', { m: Math.max(m, 0) });
}

function Health({ o }: { o: Overview }) {
  const t = useT();
  const ok = o.claude.connected;
  const cli = o.backend === 'cli';
  const address = o.publicUrl || 'http://' + o.phoneAddr;
  const loopback = !o.publicUrl && /^(127\.|localhost|\[::1\])/.test(o.phoneAddr);
  const copy = () => void copyText(address).then(done => toast.show({ text: done ? t('copy.done') : t('copy.failed') }));

  return <div className="panel">
    <div className="health">
      <div>
        <h2><span className={'dot' + (ok ? '' : ' wait')} />{t(ok ? 'admin.health.ok' : 'admin.health.down')}</h2>
        <p>{ok
          ? t(cli ? 'admin.health.okHint.cli' : o.claude.known ? 'admin.health.okHint' : 'admin.health.okUntested', { version: o.claude.version ?? '', online: o.devices.online })
          : cli && o.claude.missing ? missingCLIText(t, o.claude.missing, o.claude.command)
            : t(cli ? 'admin.health.downHint.cli' : 'admin.health.downHint')}</p>
      </div>
      <div className="acts">
        {ok
          ? <><a className="bt" href="#/logs">{t('admin.health.logs')}</a><a className="bt p" href="#/devices">{t('admin.health.addDevice')}</a></>
          : <><a className="bt" href="#/logs">{t('admin.health.logs')}</a><a className="bt p" href="#/settings">
            {t(cli ? 'admin.backend.title' : 'admin.health.checkPort')}</a></>}
      </div>
    </div>
    <div className="reach">
      <div>
        <div className="t2" style={{ marginTop: 0 }}>{t('admin.reach.label')}</div>
        <div className="addr">{address}</div>
        <div className="t2">{t(o.publicUrl ? 'admin.reach.public' : loopback ? 'admin.reach.loopback' : 'admin.reach.lan')}</div>
      </div>
      <button type="button" className="bt" onClick={copy}><Ic name="copy" />{t('admin.reach.copy')}</button>
    </div>
    {!o.publicUrl && <div className="note"><span className="dot wait" />
      <div><b>{t('admin.reach.noPublic')}</b> {t('admin.reach.noPublicHint')} <a href="#/settings">{t('admin.reach.setPublic')}</a></div></div>}
    <dl className="facts">
      <div><dt>{t(backendLabels[o.backend])}</dt>
        <dd className="mono backend-fact">{cli ? o.claude.command : t('admin.backend.debuggerPort', { port: o.claude.port })}</dd>
      </div>
      <div><dt>{t('admin.fact.running')}</dt><dd>{o.sessions.running}</dd></div>
      <div><dt>{t('admin.fact.awaiting')}</dt><dd>{o.sessions.awaiting}
        {o.sessions.awaiting > 0 && <span className="tag wait">{t('admin.fact.needsYou')}</span>}</dd></div>
    </dl>
  </div>;
}

function Activity() {
  const t = useT();
  const [all, setAll] = useState(false);
  const sessions = useQuery({ queryKey: keys.sessions, queryFn: read<Sessions>('/sessions'), refetchInterval: 5000 });
  const data = sessions.data;
  const folders = data ? (all ? data.folders : data.folders.slice(0, shown)) : [];
  const hidden = data ? data.folders.length - shown : 0;

  return <Section title={t('admin.activity.title')} aside={hidden > 0 &&
    <button type="button" className="link" onClick={() => setAll(!all)}>
      {all ? t('admin.activity.less') : t('admin.activity.all', { count: data!.folders.length })}</button>}>
    {sessions.isPending && <Skeleton rows={4} />}
    {sessions.isError && !data && <Problem text={t('admin.activity.failed')} retry={() => void sessions.refetch()} />}
    {data && data.folders.length === 0 && <div className="panel"><p className="item t2">{t('admin.activity.empty')}</p></div>}
    {folders.length > 0 && <div className="panel rows">
      {folders.map(f => <div className="item" key={f.scratch ? '#scratch' : f.cwd}>
        <span className={'dot' + (f.awaiting ? ' wait' : f.running ? '' : ' off')} />
        <div className="grow">
          <div className="t1 one">{f.scratch ? t('admin.activity.scratch') : f.name}</div>
          <div className="t2 one">{f.scratch ? t('admin.activity.scratchHint') : f.cwd}
            {f.lastActivityAt > 0 && <> · {ago(f.lastActivityAt, t)}</>}</div>
        </div>
        {f.awaiting > 0 ? <span className="tag wait">{t('admin.activity.awaiting', { count: f.awaiting })}</span>
          : f.running > 0 ? <span className="tag">{t('admin.activity.running', { count: f.running })}</span>
            : <span className="t2">{t('admin.activity.count', { count: f.count })}</span>}
      </div>)}
    </div>}
  </Section>;
}

export function OverviewPage() {
  const t = useT();
  const overview = useOverview();
  const o = overview.data;
  return <div className="col">
    <PageHead title={t('admin.nav.overview')} hint={t(o?.backend === 'cli' ? 'admin.overview.hint.cli' : 'admin.overview.hint')}
      meta={o && t('admin.overview.meta', { version: o.version, time: uptime(o.uptimeSeconds, t) })} />
    {overview.isPending && <Skeleton rows={3} height={64} />}
    {overview.isError && !o && <Problem text={t('admin.overview.failed')} retry={() => void overview.refetch()} />}
    {o && <Health o={o} />}
    <Activity />
  </div>;
}
