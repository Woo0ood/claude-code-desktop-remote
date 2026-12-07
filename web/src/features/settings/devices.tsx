import { useEffect, useId, useState } from 'react';
import { useQuery, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { call } from '../../api/http';
import { ago, elapsed } from '../../domain/format';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { Options } from '../../ui/controls';
import { copyText } from '../../ui/copy';
import { toast } from '../../ui/toast';

type Device = {
  id: string;
  name: string;
  createdAt: number;
  lastSeenAt: number;
  online?: boolean;
  via?: string;
  from?: string;
  push?: number;
};
type DeviceListData = { current?: string | null; devices: Device[] };
export type DeviceActions = {
  list: (signal: AbortSignal) => Promise<DeviceListData>;
  revoke: (id: string) => Promise<unknown>;
  rename?: (id: string, name: string) => Promise<unknown>;
};
export type PairCodeData = {
  code?: string;
  expiresAt: number;
  links: { kind: string; label: string; url: string; qr: string | null }[];
};

export function DeviceTime({ at }: { at: number }) {
  const date = new Date(at);
  return <time dateTime={date.toISOString()}>{new Intl.DateTimeFormat(language(), {
    dateStyle: 'medium', timeStyle: 'medium',
  }).format(date)}</time>;
}

/** How a device was paired, when, from where, whether it gets notifications and when it was last used. */
function facts(d: Device, me: boolean, t: ReturnType<typeof useT>): string {
  const via = d.via === 'password' ? t('devices.viaPassword') : d.via === 'code' ? t('devices.viaCode') : null;
  const paired = new Intl.DateTimeFormat(language(), { month: 'short', day: 'numeric' }).format(d.createdAt);
  return [via, t('devices.pairedOn', { date: paired }), d.from && t('devices.from', { ip: d.from }),
    d.push === undefined ? null : t(d.push > 0 ? 'devices.pushOn' : 'devices.pushOff'),
    me ? null : t('devices.seen', { when: ago(d.lastSeenAt, t) })].filter(Boolean).join(' · ');
}

function DeviceRow({ d, me, revoke, rename, refresh }: {
  d: Device;
  me: boolean;
  revoke: DeviceActions['revoke'];
  rename: DeviceActions['rename'];
  refresh: () => Promise<void>;
}) {
  const t = useT();
  const { busy, run } = useAct();
  const [action, setAction] = useState<'rename' | 'revoke' | null>(null);
  const [name, setName] = useState(d.name);
  const nameID = useId();

  const remove = () => void run(async () => {
    await revoke(d.id);
    toast.show({ text: t('devices.removed') });
    await refresh();
  });

  return (
    <li className="ln">
      <div className="grow">
        {rename ? <strong>{d.name}</strong> : d.name}
        {rename ? <>
          <small>{t(d.via === 'password' ? 'devices.viaPassword' : d.via === 'code' ? 'devices.viaCode' : 'devices.viaUnknown')}</small>
          <small>{t('devices.pairedAt')} <DeviceTime at={d.createdAt} /></small>
          <small>{t('devices.lastUsed')} <DeviceTime at={d.lastSeenAt} /></small>
          <small className={d.online ? 'device-online' : undefined}>{t(d.online ? 'devices.online' : 'devices.offline')}</small>
        </> : <>
          {me && <span className="device-this">{t('devices.this')}</span>}
          <small>{facts(d, me, t)}</small>
        </>}
        {action === 'revoke' && <small>{me ? t('devices.sureThis') : t('devices.sure')}</small>}
      </div>

      {action === 'revoke' && <>
        <Button small disabled={busy} onClick={() => setAction(null)}>{t('ui.cancel')}</Button>
        <Button small kind="danger" busy={busy} onClick={remove}>{t('devices.yes')}</Button>
      </>}
      {action === 'rename' && rename && (
        <form className="device-rename" onSubmit={event => {
          event.preventDefault();
          void run(async () => {
            await rename(d.id, name);
            await refresh();
            setAction(null);
            toast.show({ text: t('rename.done') });
          });
        }}>
          <label htmlFor={nameID}>{t('rename.label')}</label>
          <input id={nameID} className="tf" type="text" value={name} onChange={event => setName(event.target.value)} required disabled={busy} />
          <div className="ac">
            <Button small disabled={busy} onClick={() => setAction(null)}>{t('ui.cancel')}</Button>
            <Button small type="submit" kind="primary" busy={busy} disabled={!name.trim()}>{t('rename.save')}</Button>
          </div>
        </form>
      )}
      {action === null && <>
        {rename && <Button small aria-label={t('devices.renameNamed', { name: d.name })} onClick={() => {
          setName(d.name);
          setAction('rename');
        }}>{t('rename.title')}</Button>}
        <Button small aria-label={t('devices.removeNamed', { name: d.name })} onClick={() => setAction('revoke')}>
          {t('devices.remove')}
        </Button>
      </>}
    </li>
  );
}

export function DeviceList({ actions, queryKey, refreshEvery }: {
  actions: DeviceActions; queryKey: QueryKey; refreshEvery?: number;
}) {
  const t = useT();
  const cache = useQueryClient();
  const { data, isError } = useQuery({
    queryKey, queryFn: ({ signal }) => actions.list(signal), refetchInterval: refreshEvery,
  });
  const refresh = () => cache.invalidateQueries({ queryKey });
  const rows = data ? [...data.devices].sort((a, b) =>
    Number(b.id === data.current) - Number(a.id === data.current) || b.lastSeenAt - a.lastSeenAt) : [];

  return <>
    {isError && refreshEvery && <p role="alert">{t('devices.loadFailed')}</p>}
    {rows.length > 0 && <h3 className="gh">{t('devices.paired', { count: rows.length })}</h3>}
    {rows.length > 0 && <ul className="gl dev-list">{rows.map(d => (
      <DeviceRow key={d.id} d={d} me={d.id === data?.current}
        revoke={actions.revoke} rename={actions.rename} refresh={refresh} />
    ))}</ul>}
    {data && rows.length === 0 && <p className="hint">{t(actions.rename ? 'devices.empty' : 'devices.none')}</p>}
  </>;
}

const loopbackLink = (url: string) => /^https?:\/\/(127\.|localhost[:/]|\[::1\])/i.test(url);

export function PairCode({ issue, showLocal = false }: { issue: () => Promise<PairCodeData>; showLocal?: boolean }) {
  const t = useT();
  const { busy, run } = useAct();
  const [pair, setPair] = useState<PairCodeData | null>(null);
  const [kind, setKind] = useState('');
  const [left, setLeft] = useState(0);
  const make = () => void run(async () => {
    const next = await issue();
    setPair(next);
    setLeft(next.expiresAt - Date.now());
  });

  useEffect(() => {
    if (!pair) return;
    const timer = setInterval(() => {
      const remaining = pair.expiresAt - Date.now();
      setLeft(remaining);
      if (remaining <= 0 && !document.hidden) {
        clearInterval(timer);
        make();
      }
    }, 1000);
    return () => clearInterval(timer);
  }, [pair]); // A new code starts a new countdown.

  const generate = <div className="fd"><div className="h add-row"><div>{t('devices.add')}<small>{t('devices.addHint')}</small></div><Button small kind="primary" busy={busy} onClick={make}>{t('devices.make')}</Button></div></div>;
  if (!pair || (showLocal && left <= 0)) return generate;

  // A loopback link opens only on the computer itself; a "local" link on a LAN address works for other devices.
  const links = showLocal ? pair.links : pair.links.filter(link => !loopbackLink(link.url));
  const link = links.find(item => item.kind === kind) ?? links[0];
  const copyCode = () => pair.code && void copyText(pair.code).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed') }));
  if (!link) return (
    <div className="fd">
      <p className="hint">{t('devices.onlyHere')}</p>
      {pair.code && <p className="pair-code-value mono">{pair.code}</p>}
      <p className="hint">{t('devices.left', { time: elapsed(left) })}</p>
      {pair.code && <div className="ac one1"><Button onClick={copyCode}>{t('devices.copyCode')}</Button></div>}
      <p className="hint">{t('devices.onlyHereHint')}</p>
    </div>
  );

  return (
    <div className="fd">
      <p className="hint">{t('devices.scan')}</p>
      {links.length > 1 && <Options label={t('devices.address')} value={link.kind} onPick={setKind}
        options={links.map(item => ({ id: item.kind, name: showLocal
          ? t(item.kind === 'public' ? 'devices.publicLink' : 'devices.localLink', { host: item.label })
          : item.label }))} />}
      {link.qr && <div className="qr"><img src={'data:image/svg+xml;utf8,' + encodeURIComponent(link.qr)} alt={t('devices.code')} /></div>}
      {pair.code && <p className="pair-code-value mono">{pair.code}</p>}
      <p className="mono scr">{showLocal ? <a href={link.url}>{link.url}</a> : link.url}</p>
      <p className="hint">{t('devices.left', { time: elapsed(left) })}</p>
      <div className="ac one1">
        <Button onClick={() => void copyText(link.url).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed') }))}>
          {t('devices.copy')}
        </Button>
      </div>
      <p className="hint">{t('devices.warn')}</p>
    </div>
  );
}

const phoneDevices: DeviceActions = {
  list: signal => call<DeviceListData>('/api/ext/devices', { signal }),
  revoke: id => call('/api/ext/devices/revoke', { body: { id } }),
};
const issuePhoneCode = () => call<PairCodeData>('/api/ext/pair-code', { body: {} });

export function Devices() {
  return <>
    <PairCode issue={issuePhoneCode} />
    <DeviceList actions={phoneDevices} queryKey={['devices']} />
  </>;
}
