import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../api/http';
import { ago } from '../domain/format';
import { DeviceTime, PairCode, type PairCodeData } from '../features/settings/devices';
import { useT } from '../i18n';
import { useAct } from '../ui/act';
import { Button } from '../ui/button';
import { toast } from '../ui/toast';
import { adminPath, keys, read, write, type AdminDevice } from './api';
import { Card, PageHead } from './shell';

type PasswordStatus = { enabled: boolean; updatedAt: number | null };
const issueCode = () => write<PairCodeData>('/pair-code', {});

function PermanentPassword() {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [password, setPassword] = useState('');
  const status = useQuery({ queryKey: keys.password, queryFn: ({ signal }) => call<PasswordStatus>(adminPath + '/pair-password', { signal }) });
  const update = (body: { password: string } | { enabled: false }) => {
    setPassword('');
    void run(async () => {
      const next = await write<PasswordStatus>('/pair-password', body);
      await cache.cancelQueries({ queryKey: keys.password });
      cache.setQueryData(keys.password, next);
    }, failure => {
      if (failure.code !== 'INVALID_PAIR_PASSWORD') return false;
      toast.show({ text: t('admin.passwordRequirements'), tone: 'error' });
      return true;
    });
  };
  const on = status.data?.enabled;
  return <Card title={t('admin.passwordTitle')} aside={status.data &&
    <span className={'pill' + (on ? '' : ' dim')}>{t(on ? 'admin.passwordOn' : 'admin.passwordOff')}</span>}>
    <div className="card-body">
      {status.isError && <p role="alert">{t('admin.passwordLoadFailed')}</p>}
      <p className="card-note flush">{t('admin.passwordHint')}</p>
      {status.data?.updatedAt != null && <p className="card-note flush">{t('admin.passwordUpdated')} <DeviceTime at={status.data.updatedAt} /></p>}
      {status.data && <form className="inline-form" onSubmit={event => { event.preventDefault(); update({ password }); }}>
        <input className="tf" type="password" autoComplete="new-password" required aria-label={t('admin.passwordLabel')}
          placeholder={t('admin.passwordRequirements')} value={password} disabled={busy}
          onChange={event => setPassword(event.target.value)} />
        <Button type="submit" kind="primary" busy={busy}>{t(on ? 'admin.passwordRotate' : 'admin.passwordSet')}</Button>
        {on && <Button kind="danger" busy={busy} onClick={() => update({ enabled: false })}>{t('admin.passwordDisable')}</Button>}
      </form>}
    </div>
  </Card>;
}

function DeviceRow({ d }: { d: AdminDevice }) {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [mode, setMode] = useState<null | 'rename' | 'remove'>(null);
  const [name, setName] = useState(d.name);
  const refresh = () => cache.invalidateQueries({ queryKey: keys.devices });
  const lastSeen = Date.parse(d.lastSeenAt);
  const via = d.via === 'code' ? t('devices.viaCode') : d.via === 'password' ? t('devices.viaPassword') : t('devices.viaUnknown');

  return <tr>
    <td>
      {mode === 'rename'
        ? <form className="inline-form" onSubmit={event => {
          event.preventDefault();
          void run(async () => {
            await write('/devices/rename', { id: d.id, name });
            toast.show({ text: t('rename.done') });
            setMode(null);
            await refresh();
          });
        }}>
          <input className="tf" aria-label={t('rename.label')} value={name} maxLength={64} autoFocus onChange={event => setName(event.target.value)} />
          <Button type="submit" kind="primary" busy={busy} disabled={!name.trim()}>{t('rename.save')}</Button>
          <Button disabled={busy} onClick={() => setMode(null)}>{t('ui.cancel')}</Button>
        </form>
        : <>
          <b>{d.name}</b> <span className={'pill' + (d.online ? '' : ' dim')}>{t(d.online ? 'devices.online' : 'devices.offline')}</span>
          <small className="cell-sub">{via} · {t('admin.devices.pairedOn')} <DeviceTime at={Date.parse(d.createdAt)} /></small>
        </>}
    </td>
    <td className="mono">{d.from || '—'}</td>
    <td>{d.push > 0
      ? <span className="pill">{t('admin.devices.pushOn', { count: d.push })}</span>
      : <span className="pill dim">{t('admin.devices.pushOff')}</span>}</td>
    <td>{d.online ? t('admin.devices.now') : ago(lastSeen, t)}</td>
    <td className="acts">
      {mode === 'remove'
        ? <>
          <span className="confirm">{t('devices.sure')}</span>
          <Button disabled={busy} onClick={() => setMode(null)}>{t('ui.cancel')}</Button>
          <Button kind="danger" busy={busy} onClick={() => void run(async () => {
            await write('/devices/revoke', { id: d.id });
            toast.show({ text: t('devices.removed') });
            await refresh();
          })}>{t('devices.yes')}</Button>
        </>
        : mode === null && <>
          <button className="link" disabled={d.push === 0 || busy} title={d.push === 0 ? t('admin.devices.pushNeeded') : undefined}
            onClick={() => void run(async () => {
              const { sent } = await write<{ sent: number }>('/devices/test-push', { id: d.id });
              toast.show({ text: sent > 0 ? t('admin.devices.pushSent') : t('admin.devices.pushNotSent'), tone: sent > 0 ? undefined : 'error' });
            })}>{t('admin.devices.testPush')}</button>
          <button className="link" aria-label={t('devices.renameNamed', { name: d.name })} onClick={() => { setName(d.name); setMode('rename'); }}>{t('rename.title')}</button>
          <button className="link danger" aria-label={t('devices.removeNamed', { name: d.name })} onClick={() => setMode('remove')}>{t('devices.remove')}</button>
        </>}
    </td>
  </tr>;
}

function DeviceTable() {
  const t = useT();
  const list = useQuery({ queryKey: keys.devices, queryFn: read<{ devices: AdminDevice[] }>('/devices'), refetchInterval: 2500 });
  const devices = list.data?.devices ?? [];
  const online = devices.filter(d => d.online).length;
  return <Card title={t('admin.devices.listTitle')} aside={list.data && t('admin.devices.count', { total: devices.length, online })}>
    {list.isError && !list.data && <p className="card-note" role="alert">{t('devices.loadFailed')}</p>}
    {list.data && devices.length === 0 && <p className="card-note">{t('devices.empty')}</p>}
    {devices.length > 0 && <table className="admin-table">
      <thead><tr>
        <th>{t('admin.devices.colDevice')}</th><th>{t('admin.devices.colFrom')}</th><th>{t('admin.devices.colPush')}</th>
        <th>{t('devices.lastUsed')}</th><th><span className="sr">{t('admin.devices.colActions')}</span></th>
      </tr></thead>
      <tbody>{devices.map(d => <DeviceRow key={d.id} d={d} />)}</tbody>
    </table>}
  </Card>;
}

export function DevicesPage() {
  const t = useT();
  return <>
    <PageHead title={t('admin.nav.devices')} hint={t('admin.devices.hint')} />
    <div className="two">
      <Card title={t('admin.codeTitle')} aside={t('admin.codeHint')}>
        <div className="card-body pair"><PairCode issue={issueCode} showLocal /></div>
      </Card>
      <PermanentPassword />
    </div>
    <DeviceTable />
  </>;
}
