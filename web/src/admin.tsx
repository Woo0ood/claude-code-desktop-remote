import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from './api/http';
import { applyPrefs, language, prefs } from './domain/prefs';
import { DeviceList, DeviceTime, PairCode, type DeviceActions, type PairCodeData } from './features/settings/devices';
import { useT } from './i18n';
import { useAct } from './ui/act';
import { Button } from './ui/button';
import { toast, Toaster } from './ui/toast';
import './styles.css';
import './admin.css';

const adminPath = '/api/admin';
const passwordPath = adminPath + '/pair-password';
const passwordKey = ['admin', 'pair-password'];
type PasswordStatus = { enabled: boolean; updatedAt: number | null };
const cdpPath = adminPath + '/cdp';
const cdpKey = ['admin', 'cdp'];
type CDPStatus = { port: number; connected: boolean; version?: string; error?: string };

async function write<T>(path: string, body: unknown): Promise<T> {
  const { token } = await call<{ token: string }>(adminPath + '/csrf');
  return call<T>(path, { body, headers: { 'X-CCDR-CSRF': token } });
}

type AdminDevice = {
  id: string;
  name: string;
  via: string;
  createdAt: string;
  lastSeenAt: string;
  online: boolean;
};

const adminDevices: DeviceActions = {
  list: async signal => {
    const { devices } = await call<{ devices: AdminDevice[] }>(adminPath + '/devices', { signal });
    return { devices: devices.map(device => ({
      ...device,
      createdAt: Date.parse(device.createdAt),
      lastSeenAt: Date.parse(device.lastSeenAt),
    })) };
  },
  revoke: id => write(adminPath + '/devices/revoke', { id }),
  rename: (id, name) => write(adminPath + '/devices/rename', { id, name }),
};

const issueAdminCode = () => write<PairCodeData>(adminPath + '/pair-code', {});

function PermanentPassword() {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [password, setPassword] = useState('');
  const status = useQuery({
    queryKey: passwordKey, queryFn: ({ signal }) => call<PasswordStatus>(passwordPath, { signal }),
  });
  const update = (body: { password: string } | { enabled: false }) => {
    setPassword('');
    void run(async () => {
      const next = await write<PasswordStatus>(passwordPath, body);
      await cache.cancelQueries({ queryKey: passwordKey });
      cache.setQueryData(passwordKey, next);
    }, failure => {
      if (failure.code !== 'INVALID_PAIR_PASSWORD') return false;
      toast.show({ text: t('admin.passwordRequirements'), tone: 'error' });
      return true;
    });
  };

  return <section className="control-panel" aria-labelledby="admin-password-title">
    <h2 id="admin-password-title">{t('admin.passwordTitle')}</h2>
    {status.isError && <p role="alert">{t('admin.passwordLoadFailed')}</p>}
    {status.data && <>
      <p className="password-status">
        <strong>{t(status.data.enabled ? 'admin.passwordOn' : 'admin.passwordOff')}</strong>
        {status.data.updatedAt !== null && <span>{t('admin.passwordUpdated')} <DeviceTime at={status.data.updatedAt} /></span>}
      </p>
      <form onSubmit={event => {
        event.preventDefault();
        update({ password });
      }}>
        <label htmlFor="admin-password">{t('admin.passwordLabel')}</label>
        <input id="admin-password" className="tf" type="password" autoComplete="new-password" required
          aria-describedby="admin-password-requirements" value={password} disabled={busy}
          onChange={event => setPassword(event.target.value)} />
        <p id="admin-password-requirements" className="hint">{t('admin.passwordRequirements')}</p>
        <div className="ac">
          <Button type="submit" kind="primary" busy={busy}>{t(status.data.enabled ? 'admin.passwordRotate' : 'admin.passwordSet')}</Button>
          {status.data.enabled && <Button kind="danger" busy={busy} onClick={() => update({ enabled: false })}>
            {t('admin.passwordDisable')}
          </Button>}
        </div>
      </form>
    </>}
  </section>;
}

function DebuggerPort() {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [draft, setDraft] = useState<string | null>(null);
  const status = useQuery({
    queryKey: cdpKey, queryFn: ({ signal }) => call<CDPStatus>(cdpPath, { signal }), refetchInterval: 4000,
  });
  const port = draft ?? (status.data ? String(status.data.port) : '');
  const save = () => {
    const next = Number(port);
    if (!Number.isInteger(next) || next < 1 || next > 65535) {
      toast.show({ text: t('admin.cdpInvalid'), tone: 'error' });
      return;
    }
    void run(async () => {
      const saved = await write<CDPStatus>(cdpPath, { port: next });
      await cache.cancelQueries({ queryKey: cdpKey });
      cache.setQueryData(cdpKey, saved);
      setDraft(null);
      toast.show({ text: t('admin.cdpSaved', { port: saved.port }) });
    }, failure => {
      if (failure.code !== 'INVALID_PORT') return false;
      toast.show({ text: t('admin.cdpInvalid'), tone: 'error' });
      return true;
    });
  };

  return <section className="control-panel control-cdp" aria-labelledby="admin-cdp-title">
    <h2 id="admin-cdp-title">{t('admin.cdpTitle')}</h2>
    {status.isError && !status.data && <p role="alert">{t('admin.cdpLoadFailed')}</p>}
    {status.data && <div className="cdp-status" role="status">
      {status.data.connected
        ? <p className="cdp-ok">{t('admin.cdpConnected', { version: status.data.version ?? '' })}</p>
        : <>
          <p className="cdp-down">{t('admin.cdpDown')}</p>
          {status.data.error && <p className="cdp-error mono">{status.data.error}</p>}
          <p className="hint">{t('admin.cdpHint')}</p>
        </>}
    </div>}
    <form onSubmit={event => { event.preventDefault(); save(); }}>
      <label htmlFor="admin-cdp-port">{t('admin.cdpLabel')}</label>
      <div className="cdp-row">
        <input id="admin-cdp-port" className="tf" type="number" inputMode="numeric" min={1} max={65535} required
          value={port} disabled={busy || !status.data} onChange={event => setDraft(event.target.value)} />
        <Button type="submit" kind="primary" busy={busy}>{t('admin.cdpSave')}</Button>
      </div>
    </form>
  </section>;
}

function Control() {
  const t = useT();
  const locale = language();
  useEffect(() => { document.title = t('admin.title'); }, [t, locale]);

  return <>
    <main className="control">
      <header>
        <h1>{t('admin.title')}</h1>
        <select aria-label={t('look.lang')} value={locale} onChange={event =>
          prefs.getState().set({ lang: event.target.value === 'zh-CN' ? 'zh-CN' : 'en' })}>
          <option value="en">{t('lang.en')}</option>
          <option value="zh-CN">{t('lang.zh')}</option>
        </select>
      </header>
      <section className="control-panel control-devices" aria-labelledby="admin-devices-title">
        <h2 id="admin-devices-title">{t('devices.title')}</h2>
        <DeviceList actions={adminDevices} queryKey={['admin', 'devices']} refreshEvery={2500} />
      </section>
      <DebuggerPort />
      <section className="control-panel" aria-labelledby="admin-code-title">
        <h2 id="admin-code-title">{t('admin.codeTitle')}</h2>
        <PairCode issue={issueAdminCode} showLocal />
      </section>
      <PermanentPassword />
    </main>
    <Toaster />
  </>;
}

applyPrefs();
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyPrefs);
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={new QueryClient()}>
    <Control />
  </QueryClientProvider>,
);
