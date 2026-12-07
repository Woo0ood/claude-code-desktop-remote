import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../api/http';
import { ago, elapsed } from '../domain/format';
import { language } from '../domain/prefs';
import { DeviceTime, type PairCodeData } from '../features/settings/devices';
import { useT } from '../i18n';
import { useAct } from '../ui/act';
import { copyText } from '../ui/copy';
import { Menu, MenuItem, MenuLine } from '../ui/menu';
import { toast } from '../ui/toast';
import { adminPath, keys, read, write, type AdminDevice } from './api';
import { Ic, PageHead, Problem, Section, Skeleton } from './ui';

type PasswordStatus = { enabled: boolean; updatedAt: number | null };
const lifetime = 10 * 60 * 1000;
const groupCode = (code: string) => code.length === 8 ? code.slice(0, 4) + '·' + code.slice(4) : code;

function PairNow() {
  const t = useT();
  const { busy, run } = useAct();
  const [pair, setPair] = useState<PairCodeData | null>(null);
  const [kind, setKind] = useState('');
  const [left, setLeft] = useState(0);
  const make = () => void run(async () => {
    const next = await write<PairCodeData>('/pair-code', {});
    setPair(next);
    setLeft(next.expiresAt - Date.now());
  });

  useEffect(() => {
    if (!pair) return;
    const timer = setInterval(() => {
      const remaining = pair.expiresAt - Date.now();
      setLeft(remaining);
      if (remaining <= 0) { clearInterval(timer); if (!document.hidden) make(); else setPair(null); }
    }, 1000);
    return () => clearInterval(timer);
  }, [pair]); // A new code starts a new countdown.

  const link = pair && (pair.links.find(l => l.kind === kind) ?? pair.links.find(l => l.kind === 'public') ?? pair.links[0]);
  const copy = () => link && void copyText(link.url).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed') }));

  if (!pair || !link) return <div className="pair">
    <div className="qr-box is-empty"><Ic name="phone" /></div>
    <div>
      <div className="t1">{t('admin.pair.title')}</div>
      <p className="t2" style={{ maxWidth: '46ch' }}>{t('admin.pair.intro')}</p>
      <div className="acts"><button type="button" className="bt p" disabled={busy} aria-busy={busy || undefined} onClick={make}>{t('admin.pair.make')}</button></div>
    </div>
  </div>;

  return <div className="pair">
    <div className="qr-box">{link.qr && <img src={'data:image/svg+xml;utf8,' + encodeURIComponent(link.qr)} alt={t('devices.code')} />}</div>
    <div>
      <div className="t2" style={{ marginTop: 0 }}>{t('admin.pair.scan')}</div>
      {pair.code && <div className="code" aria-label={pair.code}>{groupCode(pair.code)}</div>}
      <div className="timer"><span className="bar"><i style={{ width: `${Math.max(0, Math.min(100, left / lifetime * 100))}%` }} /></span>
        {t('admin.pair.left', { time: elapsed(Math.max(left, 0)) })}</div>
      {pair.links.length > 1 && <div className="segmented" role="radiogroup" aria-label={t('devices.address')} style={{ marginTop: 12 }}>
        {pair.links.map(l => <button key={l.kind} type="button" role="radio" aria-checked={l.kind === link.kind}
          className={l.kind === link.kind ? 'on' : undefined} onClick={() => setKind(l.kind)}>
          {t(l.kind === 'public' ? 'admin.pair.public' : 'admin.pair.local')}</button>)}
      </div>}
      <div className="link-url">{link.url}</div>
      <div className="acts">
        <button type="button" className="bt" onClick={copy}><Ic name="copy" />{t('devices.copy')}</button>
        <button type="button" className="bt g" disabled={busy} onClick={make}>{t('admin.pair.another')}</button>
      </div>
      <p className="warn">{t('devices.warn')}</p>
    </div>
  </div>;
}

function PermanentPassword() {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState('');
  const [confirmOff, setConfirmOff] = useState(false);
  const status = useQuery({ queryKey: keys.password, queryFn: ({ signal }) => call<PasswordStatus>(adminPath + '/pair-password', { signal }) });
  const on = !!status.data?.enabled;
  const update = (body: { password: string } | { enabled: false }) => void run(async () => {
    const next = await write<PasswordStatus>('/pair-password', body);
    await cache.cancelQueries({ queryKey: keys.password });
    cache.setQueryData(keys.password, next);
    setPassword(''); setConfirmOff(false);
    toast.show({ text: t('enabled' in body ? 'admin.password.turnedOff' : 'admin.password.saved') });
  }, failure => {
    if (failure.code !== 'INVALID_PAIR_PASSWORD') return false;
    toast.show({ text: t('admin.passwordRequirements'), tone: 'error' });
    return true;
  });

  return <>
    <button type="button" className="disclose" aria-expanded={open} onClick={() => setOpen(!open)}>
      <Ic name="chevron" />
      <span className="grow"><b>{t('admin.password.title')}</b>
        <span className="t2" style={{ marginLeft: 8 }}>{status.data ? t(on ? 'admin.password.onHint' : 'admin.password.offHint') : ''}</span></span>
      {status.data && <span className={'tag' + (on ? '' : ' mute')}>{t(on ? 'admin.passwordOn' : 'admin.passwordOff')}</span>}
    </button>
    {open && <div className="password">
      <p className="t2" style={{ marginTop: 0 }}>{t('admin.passwordHint')}</p>
      {status.data?.updatedAt != null && <p className="t2">{t('admin.passwordUpdated')} <DeviceTime at={status.data.updatedAt} /></p>}
      <form className="form" onSubmit={event => { event.preventDefault(); update({ password }); }}>
        <input className="field" type="password" autoComplete="new-password" required aria-label={t('admin.passwordLabel')}
          aria-describedby="password-rules" value={password} disabled={busy} onChange={event => setPassword(event.target.value)} />
        <button type="submit" className="bt p" disabled={busy || !password}>{t(on ? 'admin.passwordRotate' : 'admin.passwordSet')}</button>
        {on && !confirmOff && <button type="button" className="bt" disabled={busy} onClick={() => setConfirmOff(true)}>{t('admin.passwordDisable')}</button>}
      </form>
      <p id="password-rules" className="t2">{t('admin.passwordRequirements')}</p>
      {confirmOff && <div className="confirm-row" style={{ margin: '10px 0 0', paddingLeft: 14, borderRadius: 8 }}>
        <p>{t('admin.password.offConfirm')}</p>
        <button type="button" className="bt sm" onClick={() => setConfirmOff(false)}>{t('ui.cancel')}</button>
        <button type="button" className="bt sm d1" disabled={busy} onClick={() => update({ enabled: false })}>{t('admin.passwordDisable')}</button>
      </div>}
    </div>}
  </>;
}

function DeviceRow({ d }: { d: AdminDevice }) {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [mode, setMode] = useState<null | 'rename' | 'remove'>(null);
  const [name, setName] = useState(d.name);
  const refresh = () => cache.invalidateQueries({ queryKey: keys.devices });
  const via = d.via === 'code' ? t('devices.viaCode') : d.via === 'password' ? t('devices.viaPassword') : t('devices.viaUnknown');
  const paired = new Intl.DateTimeFormat(language(), { month: 'short', day: 'numeric' }).format(Date.parse(d.createdAt));
  const facts = [via, t('admin.devices.pairedOn', { date: paired }), d.from && t('admin.devices.from', { ip: d.from }),
    t(d.push > 0 ? 'admin.devices.pushOn' : 'admin.devices.pushOff')].filter(Boolean).join(' · ');
  const testPush = () => void run(async () => {
    const { sent } = await write<{ sent: number }>('/devices/test-push', { id: d.id });
    toast.show({ text: sent > 0 ? t('admin.devices.pushSent') : t('admin.devices.pushNotSent'), tone: sent > 0 ? undefined : 'error' });
  });

  return <div>
    <div className="item">
      <span className="device-icon"><Ic name="phone" /></span>
      {mode === 'rename'
        ? <form className="rename" onSubmit={event => {
          event.preventDefault();
          void run(async () => {
            await write('/devices/rename', { id: d.id, name });
            toast.show({ text: t('rename.done') });
            setMode(null);
            await refresh();
          });
        }}>
          <input className="field" aria-label={t('rename.label')} value={name} maxLength={64} autoFocus
            onKeyDown={event => { if (event.key === 'Escape') setMode(null); }} onChange={event => setName(event.target.value)} />
          <button type="submit" className="bt p" disabled={busy || !name.trim()}>{t('rename.save')}</button>
          <button type="button" className="bt g" onClick={() => setMode(null)}>{t('ui.cancel')}</button>
        </form>
        : <div className="grow">
          <div className="t1">{d.name} {d.online && <span className="tag" style={{ marginLeft: 6 }}>{t('devices.online')}</span>}</div>
          <div className="t2 one">{facts}</div>
        </div>}
      {mode !== 'rename' && <span className="t2" style={{ marginTop: 0 }}>{d.online ? t('admin.devices.now') : ago(Date.parse(d.lastSeenAt), t)}</span>}
      {mode === null && <Menu label={t('admin.devices.actions', { name: d.name })} trigger={
        <button type="button" className="bt g icon" aria-label={t('admin.devices.actions', { name: d.name })}><Ic name="more" bold /></button>}>
        <MenuItem onPick={testPush} disabled={d.push === 0}><Ic name="bell" />{t(d.push === 0 ? 'admin.devices.testPushOff' : 'admin.devices.testPush')}</MenuItem>
        <MenuItem onPick={() => { setName(d.name); setMode('rename'); }}><Ic name="pencil" />{t('rename.title')}</MenuItem>
        <MenuLine />
        <MenuItem danger onPick={() => setMode('remove')}><Ic name="trash" />{t('admin.devices.remove')}</MenuItem>
      </Menu>}
    </div>
    {mode === 'remove' && <div className="confirm-row">
      <p>{t('admin.devices.removeConfirm', { name: d.name })}</p>
      <button type="button" className="bt sm" onClick={() => setMode(null)}>{t('ui.cancel')}</button>
      <button type="button" className="bt sm d1" disabled={busy} onClick={() => void run(async () => {
        await write('/devices/revoke', { id: d.id });
        toast.show({ text: t('devices.removed') });
        await refresh();
      })}>{t('devices.yes')}</button>
    </div>}
  </div>;
}

function DeviceList() {
  const t = useT();
  const list = useQuery({ queryKey: keys.devices, queryFn: read<{ devices: AdminDevice[] }>('/devices'), refetchInterval: 2500 });
  const devices = list.data?.devices ?? [];
  const online = devices.filter(d => d.online).length;
  return <Section title={t('admin.devices.listTitle', { count: devices.length })} aside={list.data && devices.length > 0 && t('admin.devices.online', { count: online })}>
    {list.isPending && <Skeleton rows={2} />}
    {list.isError && !list.data && <Problem text={t('devices.loadFailed')} retry={() => void list.refetch()} />}
    {list.data && devices.length === 0 && <div className="panel"><p className="item t2">{t('admin.devices.empty')}</p></div>}
    {devices.length > 0 && <div className="panel rows">{devices.map(d => <DeviceRow key={d.id} d={d} />)}</div>}
  </Section>;
}

export function DevicesPage() {
  const t = useT();
  return <div className="col">
    <PageHead title={t('admin.nav.devices')} hint={t('admin.devices.hint')} />
    <div className="section-head"><h2>{t('admin.pair.section')}</h2></div>
    <div className="panel"><PairNow /><PermanentPassword /></div>
    <DeviceList />
  </div>;
}
