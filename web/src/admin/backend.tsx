import { useEffect, useState } from 'react';
import { AlertDialog } from 'radix-ui';
import { asFailure, failureText } from '../api/errors';
import { useT, type T } from '../i18n';
import { read, write, type Backend, type BackendStatus, type MissingCLI } from './api';
import { Section, Skeleton } from './ui';

export const backendLabels = { desktop: 'admin.backend.desktop', cli: 'admin.backend.cli' } as const;
const backends = ['desktop', 'cli'] as const;
const readBackend = read<BackendStatus>('/backend');

export function missingCLIText(t: T, missing: MissingCLI, command?: string) {
  return missing === 'path-search' ? t('admin.backend.commandNotOnPath') : t('admin.backend.commandNotFound', { path: command ?? '' });
}

export function Connection({ status }: { status?: BackendStatus }) {
  const t = useT();
  const [target, setTarget] = useState<Backend | null>(null);
  const [saving, setSaving] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [takingLonger, setTakingLonger] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!restarting || !target) return;
    const controller = new AbortController();
    let timer: number;
    const slow = window.setTimeout(() => setTakingLonger(true), 30_000);
    async function poll() {
      try {
        const next = await readBackend({ signal: controller.signal });
        if (next.active === target && !controller.signal.aborted) {
          location.reload();
          return;
        }
      } catch { /* The control listener is closing or still starting. */ }
      if (!controller.signal.aborted) timer = window.setTimeout(poll, 1000);
    }
    timer = window.setTimeout(poll, 1000);
    return () => { controller.abort(); clearTimeout(timer); clearTimeout(slow); };
  }, [restarting, target]);

  async function confirm() {
    if (!target || saving || restarting) return;
    setSaving(true);
    setError('');
    try {
      const result = await write<{ restarting: boolean }>('/backend', { backend: target });
      if (result.restarting) setRestarting(true);
      else location.reload();
    } catch (e) {
      const failure = asFailure(e);
      if (failure.code === 'BACKEND_RESTARTING') setRestarting(true);
      else setError(failureText(failure, t));
    } finally { setSaving(false); }
  }

  return <Section title={t('admin.backend.title')} aside={status?.lock && t('admin.backend.locked', { source: status.lock })}>
    {!status ? <Skeleton rows={2} /> : <div className="panel rows">
      {backends.map(backend => {
        const active = status.active === backend;
        const unavailable = backend === 'desktop' && !status.desktopSupported;
        const check = status[backend];
        const name = t(backendLabels[backend]);
        return <div className="item" key={backend}>
          <div className="grow">
            <div className="t1">{name}</div>
            <div className="t2">{t(backend === 'desktop' ? 'admin.backend.desktopHint' : 'admin.backend.cliHint')}</div>
            <div className="t2 backend-status">
              {unavailable ? t('error.DESKTOP_BACKEND_UNSUPPORTED') : check && <>
                <span className={'dot' + (check.connected ? '' : ' wait')} />
                {backend === 'desktop' ? t(check.connected ? 'admin.backend.debuggerOn' : 'admin.backend.debuggerOff', { port: status.desktop?.port ?? '' })
                  : check.connected ? check.version
                    : status.cli.missing ? missingCLIText(t, status.cli.missing, status.cli.command) : t('admin.backend.commandOff')}
              </>}
            </div>
          </div>
          {active ? <span className="tag">{t('admin.backend.active')}</span>
            : <button type="button" className="bt sm" disabled={unavailable || !!status.lock || saving || restarting}
              aria-label={t('admin.backend.switchTitle', { backend: name })}
              onClick={() => { setTarget(backend); setError(''); }}>{t('admin.backend.switch')}</button>}
        </div>;
      })}
    </div>}
    <AlertDialog.Root open={target !== null} onOpenChange={open => { if (!open && !saving && !restarting) setTarget(null); }}>
      <AlertDialog.Portal>
        <AlertDialog.Overlay className="admin-dialog-overlay" />
        <AlertDialog.Content className="panel admin-dialog" onEscapeKeyDown={event => { if (saving || restarting) event.preventDefault(); }}>
          <AlertDialog.Title>{target && t('admin.backend.switchTitle', { backend: t(backendLabels[target]) })}</AlertDialog.Title>
          <AlertDialog.Description>{t('admin.backend.confirm')}</AlertDialog.Description>
          {error && <p className="field-error" role="alert">{error}</p>}
          {restarting ? <p role="status" className="t2"><span className="dot wait" /> {t('admin.backend.restarting')}
            {takingLonger && <> {t('admin.backend.restartingSlow')}</>}</p>
            : <div className="acts">
              <AlertDialog.Cancel asChild><button type="button" className="bt" disabled={saving}>{t('ui.cancel')}</button></AlertDialog.Cancel>
              <button type="button" className="bt p" disabled={saving} onClick={() => void confirm()}>
                {t(saving ? 'admin.backend.checking' : 'admin.backend.confirmButton')}
              </button>
            </div>}
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  </Section>;
}
