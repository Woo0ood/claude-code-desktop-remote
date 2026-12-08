import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { Failure } from '../api/errors';
import { asFailure, failureText } from '../api/errors';
import { useT } from '../i18n';
import { Switch } from '../ui/controls';
import { keys, read, write, type BackendStatus, type CDPStatus, type NewSession, type Settings, type SettingsPatch } from './api';
import { Connection } from './backend';
import { PageHead, Problem, Section, Skeleton, useAutoSave, useSavedFlash } from './ui';

const efforts = [
  ['', 'admin.effort.follow'], ['low', 'effort.low'], ['medium', 'effort.medium'],
  ['high', 'effort.high'], ['xhigh', 'effort.extra'], ['max', 'effort.max'],
] as const;

function useSettingsWriter() {
  const cache = useQueryClient();
  const { mutateAsync } = useMutation({ scope: { id: 'admin-settings' }, mutationFn: async (patch: SettingsPatch) => {
    const next = await write<Settings>('/settings', patch);
    await cache.cancelQueries({ queryKey: keys.settings });
    cache.setQueryData(keys.settings, next);
    if (patch.cli?.command !== undefined) {
      void cache.invalidateQueries({ queryKey: keys.backend });
    }
    if (patch.cli?.command !== undefined || patch.cli?.importSdkSessions !== undefined) {
      void cache.invalidateQueries({ queryKey: keys.overview });
    }
    if (patch.cli?.importSdkSessions !== undefined) {
      void cache.invalidateQueries({ queryKey: keys.sessions });
    }
  } });
  return mutateAsync;
}

function useDescribe(invalidKey: string, invalidCode: string) {
  const t = useT();
  // A value rejected here before sending carries its own message; server refusals map to plain text.
  return (f: Failure) => (f.code === invalidCode ? t(invalidKey as 'admin.settings.invalid') : !f.code && f.detail ? f.detail : failureText(f, t));
}

function Row({ id, label, desc, top, children }: { id?: string; label: string; desc?: string; top?: boolean; children: React.ReactNode }) {
  return <div className={'setting' + (top ? ' top' : '')}>
    <div>{id ? <label className="t1" htmlFor={id}>{label}</label> : <div className="t1">{label}</div>}
      {desc && <div className="desc">{desc}</div>}</div>
    {children}
  </div>;
}

function PublicURL({ value }: { value: string }) {
  const t = useT();
  const cache = useQueryClient();
  const save = useSettingsWriter();
  const field = useAutoSave(value, async v => {
    await save({ publicUrl: v });
    void cache.invalidateQueries({ queryKey: keys.overview });
  }, useDescribe('admin.public.invalid', 'INVALID_SETTINGS'));
  return <Row id="public-url" label={t('admin.public.label')} desc={t('admin.public.hint')}>
    <div className="ctl-col">
      <div className="ctl">
        {field.flash && <span className="saved">{t('admin.settings.saved')}</span>}
        <input id="public-url" className="field mono" style={{ width: 300, fontSize: 13 }} type="url" inputMode="url" spellCheck={false}
          autoComplete="off" placeholder="https://ccdr.example.com" value={field.value} disabled={field.busy}
          aria-invalid={!!field.error || undefined} onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()}
          onKeyDown={event => { if (event.key === 'Enter') void field.commit(); }} />
      </div>
      {field.error && <div className="field-error">{field.error}</div>}
    </div>
  </Row>;
}

function DebuggerPort() {
  const t = useT();
  const cache = useQueryClient();
  const status = useQuery({ queryKey: keys.cdp, queryFn: read<CDPStatus>('/cdp'), refetchInterval: 4000 });
  const s = status.data;
  const field = useAutoSave(s ? String(s.port) : '', async value => {
    const port = Number(value);
    if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error(t('admin.cdpInvalid'));
    const saved = await write<CDPStatus>('/cdp', { port });
    await cache.cancelQueries({ queryKey: keys.cdp });
    cache.setQueryData(keys.cdp, saved);
    void cache.invalidateQueries({ queryKey: keys.overview });
    void cache.invalidateQueries({ queryKey: keys.backend });
  }, useDescribe('admin.cdpInvalid', 'INVALID_PORT'));
  const error = field.error || (s && !s.connected ? s.error : '');

  return <Row id="cdp-port" label={t('admin.cdpLabel')} desc={t('admin.cdpHint')}>
    <div className="ctl-col">
      <div className="ctl">
        {field.flash ? <span className="saved">{t('admin.settings.saved')}</span>
          : s && <span className={'tag' + (s.connected ? '' : ' stop')}>{t(s.connected ? 'admin.link.on' : 'admin.link.off')}</span>}
        <input id="cdp-port" className="field mono" style={{ width: 96, fontSize: 13 }} type="number" inputMode="numeric" min={1} max={65535}
          value={field.value} disabled={!s || field.busy} aria-invalid={!!field.error || undefined}
          onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()}
          onKeyDown={event => { if (event.key === 'Enter') void field.commit(); }} />
      </div>
      {error && <div className="field-error mono" style={{ maxWidth: 300, textAlign: 'right' }}>{error}</div>}
    </div>
  </Row>;
}

function CLICommand({ settings }: { settings: Settings }) {
  const t = useT();
  const save = useSettingsWriter();
  const field = useAutoSave(settings.cli.command, async value => {
    await save({ cli: { command: value } });
  }, f => failureText(f, t));
  return <Row id="cli-command" label={t('admin.cli.command')} desc={t(settings.cliCommandLocked ? 'error.CLI_COMMAND_LOCKED' : 'admin.cli.commandHint')}>
    <div className="ctl-col">
      <div className="ctl">
        {field.flash && <span className="saved">{t('admin.settings.saved')}</span>}
        <input id="cli-command" className="field mono" style={{ width: 240 }} type="text" value={field.value}
          autoComplete="off" spellCheck={false} disabled={settings.cliCommandLocked || field.busy} aria-invalid={!!field.error || undefined}
          onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()}
          onKeyDown={event => { if (event.key === 'Enter') void field.commit(); }} />
      </div>
      {field.error && <div className="field-error">{field.error}</div>}
    </div>
  </Row>;
}

function CLIIdle({ value }: { value: number }) {
  const t = useT();
  const save = useSettingsWriter();
  const field = useAutoSave(String(value), async value => {
    const idleMinutes = Number(value);
    if (!Number.isInteger(idleMinutes) || idleMinutes < 1 || idleMinutes > 1440) throw new Error(t('admin.cli.idleInvalid'));
    await save({ cli: { idleMinutes } });
  }, useDescribe('admin.cli.idleInvalid', 'INVALID_SETTINGS'));
  return <Row id="cli-idle" label={t('admin.cli.idle')} desc={t('admin.cli.idleHint')}>
    <div className="ctl-col">
      <div className="ctl">
        {field.flash && <span className="saved">{t('admin.settings.saved')}</span>}
        <span className="unit-field"><input id="cli-idle" className="field" style={{ width: 96 }} type="number" inputMode="numeric" min={1} max={1440}
          value={field.value} disabled={field.busy} aria-invalid={!!field.error || undefined}
          onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()}
          onKeyDown={event => { if (event.key === 'Enter') void field.commit(); }} /><span>{t('admin.cli.idleUnit')}</span></span>
      </div>
      {field.error && <div className="field-error">{field.error}</div>}
    </div>
  </Row>;
}

function IdleGate({ value }: { value: number }) {
  const t = useT();
  const save = useSettingsWriter();
  const field = useAutoSave(String(value), async v => {
    const n = Number(v);
    if (!Number.isInteger(n) || n < 0 || n > 3600) throw new Error(t('admin.idle.invalid'));
    await save({ idleGateSeconds: n });
  }, useDescribe('admin.idle.invalid', 'INVALID_SETTINGS'));
  return <Row id="idle" label={t('admin.idle.label')} desc={t('admin.idle.hint')}>
    <div className="ctl-col">
      <div className="ctl">
        {field.flash && <span className="saved">{t('admin.settings.saved')}</span>}
        <span className="unit-field"><input id="idle" className="field" style={{ width: 96 }} type="number" inputMode="numeric" min={0} max={3600}
          value={field.value} disabled={field.busy} aria-invalid={!!field.error || undefined}
          onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()}
          onKeyDown={event => { if (event.key === 'Enter') void field.commit(); }} /><span>{t('admin.idle.unit')}</span></span>
      </div>
      {field.error && <div className="field-error">{field.error}</div>}
    </div>
  </Row>;
}

function SettingSwitch({ value, save, label, desc, disabled }: {
  value: boolean; save: (on: boolean) => Promise<void>; label: string; desc?: string; disabled?: boolean;
}) {
  const t = useT();
  const [draft, setDraft] = useState<boolean | null>(null);
  const [error, setError] = useState('');
  const [flash, showFlash] = useSavedFlash();
  const latest = useRef<boolean | null>(null);
  const saving = useRef(false);
  const change = async (on: boolean) => {
    latest.current = on;
    setDraft(on);
    setError('');
    if (saving.current) return;
    saving.current = true;
    try {
      while (latest.current !== null) {
        const next: boolean = latest.current;
        latest.current = null;
        try {
          await save(next);
          if (latest.current === next) latest.current = null;
          if (latest.current === null) {
            setDraft(null);
            showFlash();
          }
        } catch (e) {
          if (latest.current === null) setError(failureText(asFailure(e), t));
        }
      }
    } finally { saving.current = false; }
  };
  return <Row label={label} desc={desc}>
    <div className="ctl-col"><div className="ctl">
      {flash && draft === null && <span className="saved">{t('admin.settings.saved')}</span>}
      <Switch label={label} on={draft ?? value} disabled={disabled} onChange={on => void change(on)} />
    </div>{error && <div className="field-error">{error}</div>}</div>
  </Row>;
}

function Toggle({ s, name, label, desc }: { s: Settings; name: 'enabled' | 'awaiting' | 'done'; label: string; desc?: string }) {
  const save = useSettingsWriter();
  return <SettingSwitch value={s.notifications[name]} save={on => save({ notifications: { [name]: on } })}
    label={label} desc={desc} disabled={name !== 'enabled' && !s.notifications.enabled} />;
}

function NewSessionField({ s, part, label, desc }: { s: Settings; part: keyof NewSession; label: string; desc?: string }) {
  const t = useT();
  const save = useSettingsWriter();
  const field = useAutoSave(s.newSession[part], async value => {
    await save({ newSession: { ...s.newSession, [part]: value } });
  }, useDescribe('admin.settings.invalid', 'INVALID_SETTINGS'));
  const id = 'new-' + part;
  const models = s.models.includes(s.newSession.model) || !s.newSession.model ? s.models : [s.newSession.model, ...s.models];
  const commitNow = (v: string) => { field.set(v); void field.commit(v); };

  return <Row id={id} label={label} desc={desc} top={part === 'instructions'}>
    <div className="ctl-col"><div className="ctl">
      {field.flash && <span className="saved">{t('admin.settings.saved')}</span>}
      {part === 'model' && <select id={id} className="field" style={{ width: 220 }} value={field.value} disabled={field.busy} onChange={event => commitNow(event.target.value)}>
        <option value="">{t('admin.newSession.followClaude')}</option>
        {models.map(m => <option key={m} value={m}>{m}</option>)}
      </select>}
      {part === 'effort' && <select id={id} className="field" style={{ width: 220 }} value={field.value} disabled={field.busy} onChange={event => commitNow(event.target.value)}>
        {efforts.map(([v, key]) => <option key={v} value={v}>{t(key)}</option>)}
      </select>}
      {part === 'instructions' && <textarea id={id} className="field" style={{ width: 300 }} rows={3} maxLength={2000}
        placeholder={t('admin.newSession.instructionsPlaceholder')} value={field.value} disabled={field.busy}
        onChange={event => field.set(event.target.value)} onBlur={() => void field.commit()} />}
    </div>{field.error && <div className="field-error">{field.error}</div>}</div>
  </Row>;
}

export function SettingsPage() {
  const t = useT();
  const save = useSettingsWriter();
  const connection = useQuery({ queryKey: keys.backend, queryFn: read<BackendStatus>('/backend'), refetchInterval: 4000 });
  const settings = useQuery({ queryKey: keys.settings, queryFn: read<Settings>('/settings') });
  const s = settings.data;
  const backend = connection.data?.active;
  return <div className="col narrow">
    <PageHead title={t('admin.nav.settings')} hint={s && t('admin.settings.hint', { path: s.settingsPath })} />
    {connection.isError && !connection.data
      ? <Problem text={t('admin.backend.failed')} retry={() => void connection.refetch()} />
      : <Connection status={connection.data} />}
    {backend && <Section title={t(backend === 'desktop' ? 'admin.connect.title' : 'admin.backend.cli')}>
      <div className="panel rows">
        {backend === 'desktop' && <DebuggerPort />}
        {backend === 'desktop' && s && <IdleGate value={s.idleGateSeconds} />}
        {backend === 'cli' && s && <>
          <CLICommand settings={s} />
          <CLIIdle value={s.cli.idleMinutes} />
          <SettingSwitch value={s.cli.importSdkSessions} label={t('admin.cli.importSdkSessions')}
            save={on => save({ cli: { importSdkSessions: on } })} />
          {s.cliResumeOffReason
            ? <Row label={t('admin.cli.autoContinue')} desc={t('admin.cli.autoContinueHint')}>
                {t(s.cliResumeOffReason === 'off_by_org' ? 'usage.continueOffByOrg' : 'usage.continueOffByOwnSettings')}
              </Row>
            : <SettingSwitch value={s.cli.autoContinue} label={t('admin.cli.autoContinue')} desc={t('admin.cli.autoContinueHint')}
                save={on => save({ cli: { autoContinue: on } })} />}
        </>}
        {!s && <div className="item" aria-busy="true"><div className="skeleton" style={{ height: 12, width: '40%' }} /></div>}
      </div>
    </Section>}
    {settings.isError && !s && <Problem text={t('admin.settings.failed')} retry={() => void settings.refetch()} />}
    <Section title={t('admin.public.title')}>
      {s ? <div className="panel rows"><PublicURL value={s.publicUrl} /></div> : <Skeleton rows={1} />}
    </Section>
    <Section title={t('admin.notify.title')}>
      {settings.isPending ? <Skeleton rows={3} /> : s && <div className="panel rows">
        <Toggle s={s} name="enabled" label={t('admin.notify.enabled')} desc={t('admin.notify.enabledHint')} />
        <Toggle s={s} name="awaiting" label={t('admin.notify.awaiting')} desc={t('admin.notify.awaitingHint')} />
        <Toggle s={s} name="done" label={t('admin.notify.done')} desc={t('admin.notify.doneHint')} />
      </div>}
    </Section>
    <Section title={t('admin.newSession.title')} aside={t('admin.newSession.hint')}>
      {settings.isPending ? <Skeleton rows={3} /> : s && <div className="panel rows">
        <NewSessionField s={s} part="model" label={t('admin.newSession.model')} desc={s.models.length === 0 ? t('admin.newSession.noModels') : undefined} />
        <NewSessionField s={s} part="effort" label={t('effort.title')} />
        <NewSessionField s={s} part="instructions" label={t('admin.newSession.instructions')} desc={t('admin.newSession.instructionsHint')} />
      </div>}
    </Section>
  </div>;
}
