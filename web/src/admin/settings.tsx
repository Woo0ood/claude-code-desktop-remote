import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useT } from '../i18n';
import { useAct } from '../ui/act';
import { Button } from '../ui/button';
import { Switch } from '../ui/controls';
import { toast } from '../ui/toast';
import { keys, read, write, type CDPStatus, type NewSession, type Settings, type SettingsPatch } from './api';
import { Card, PageHead } from './shell';

const efforts = [
  ['', 'admin.effort.follow'], ['low', 'effort.low'], ['medium', 'effort.medium'],
  ['high', 'effort.high'], ['xhigh', 'effort.extra'], ['max', 'effort.max'],
] as const;

function useSaveSettings() {
  const t = useT();
  const cache = useQueryClient();
  const act = useAct();
  const save = (patch: SettingsPatch, after?: () => void) => void act.run(async () => {
    const next = await write<Settings>('/settings', patch);
    await cache.cancelQueries({ queryKey: keys.settings });
    cache.setQueryData(keys.settings, next);
    toast.show({ text: t('admin.settings.saved') });
    after?.();
  }, failure => {
    if (failure.code !== 'INVALID_SETTINGS') return false;
    toast.show({ text: t('admin.settings.invalid'), tone: 'error' });
    return true;
  });
  return { busy: act.busy, save };
}

function DebuggerPort() {
  const t = useT();
  const cache = useQueryClient();
  const { busy, run } = useAct();
  const [draft, setDraft] = useState<string | null>(null);
  const status = useQuery({ queryKey: keys.cdp, queryFn: read<CDPStatus>('/cdp'), refetchInterval: 4000 });
  const port = draft ?? (status.data ? String(status.data.port) : '');
  const save = () => {
    const next = Number(port);
    if (!Number.isInteger(next) || next < 1 || next > 65535) {
      toast.show({ text: t('admin.cdpInvalid'), tone: 'error' });
      return;
    }
    void run(async () => {
      const saved = await write<CDPStatus>('/cdp', { port: next });
      await cache.cancelQueries({ queryKey: keys.cdp });
      cache.setQueryData(keys.cdp, saved);
      void cache.invalidateQueries({ queryKey: keys.overview });
      setDraft(null);
      toast.show({ text: t('admin.cdpSaved', { port: saved.port }) });
    }, failure => {
      if (failure.code !== 'INVALID_PORT') return false;
      toast.show({ text: t('admin.cdpInvalid'), tone: 'error' });
      return true;
    });
  };
  const s = status.data;
  return <form className="row setting" onSubmit={event => { event.preventDefault(); save(); }}>
    <div className="grow">
      <label htmlFor="admin-cdp-port"><b>{t('admin.cdpLabel')}</b></label>
      <small>{t('admin.cdpHint')}</small>
      {s && !s.connected && s.error && <small className="setting-error mono">{s.error}</small>}
    </div>
    {s && <span className={'pill' + (s.connected ? '' : ' warn')}>{t(s.connected ? 'admin.link.on' : 'admin.link.off')}</span>}
    <input id="admin-cdp-port" className="tf mono num-input" type="number" inputMode="numeric" min={1} max={65535} required
      value={port} disabled={busy || !s} onChange={event => setDraft(event.target.value)} />
    <Button type="submit" busy={busy} disabled={draft === null}>{t('admin.cdpSave')}</Button>
  </form>;
}

function IdleGate({ value }: { value: number }) {
  const t = useT();
  const { busy, save } = useSaveSettings();
  const [draft, setDraft] = useState<string | null>(null);
  const shown = draft ?? String(value);
  return <form className="row setting" onSubmit={event => {
    event.preventDefault();
    const next = Number(shown);
    if (!Number.isInteger(next) || next < 0 || next > 3600) {
      toast.show({ text: t('admin.idle.invalid'), tone: 'error' });
      return;
    }
    save({ idleGateSeconds: next }, () => setDraft(null));
  }}>
    <div className="grow">
      <label htmlFor="admin-idle"><b>{t('admin.idle.label')}</b></label>
      <small>{t('admin.idle.hint')}</small>
    </div>
    <span className="unit-input">
      <input id="admin-idle" className="tf mono num-input" type="number" inputMode="numeric" min={0} max={3600} required
        value={shown} disabled={busy} onChange={event => setDraft(event.target.value)} />
      <span>{t('admin.idle.unit')}</span>
    </span>
    <Button type="submit" busy={busy} disabled={draft === null}>{t('admin.settings.save')}</Button>
  </form>;
}

function NotificationSwitches({ s }: { s: Settings }) {
  const t = useT();
  const { busy, save } = useSaveSettings();
  const rows = [
    ['enabled', 'admin.notify.enabled', 'admin.notify.enabledHint'],
    ['awaiting', 'admin.notify.awaiting', 'admin.notify.awaitingHint'],
    ['done', 'admin.notify.done', 'admin.notify.doneHint'],
  ] as const;
  return <Card title={t('admin.notify.title')}>
    {rows.map(([key, label, hint]) => <div className="row setting" key={key}>
      <div className="grow"><b>{t(label)}</b><small>{t(hint)}</small></div>
      <Switch label={t(label)} on={s.notifications[key]} disabled={busy || (key !== 'enabled' && !s.notifications.enabled)}
        onChange={on => save({ notifications: { [key]: on } })} />
    </div>)}
  </Card>;
}

function NewSessionDefaults({ s }: { s: Settings }) {
  const t = useT();
  const { busy, save } = useSaveSettings();
  const [draft, setDraft] = useState<NewSession | null>(null);
  const value = draft ?? s.newSession;
  const set = (patch: Partial<NewSession>) => setDraft({ ...value, ...patch });
  const models = s.models.includes(value.model) || value.model === '' ? s.models : [value.model, ...s.models];
  return <Card title={t('admin.newSession.title')} aside={t('admin.newSession.hint')}>
    <form onSubmit={event => { event.preventDefault(); save({ newSession: value }, () => setDraft(null)); }}>
      <div className="row setting">
        <div className="grow"><label htmlFor="admin-model"><b>{t('admin.newSession.model')}</b></label>
          {s.models.length === 0 && <small>{t('admin.newSession.noModels')}</small>}</div>
        <select id="admin-model" className="tf" value={value.model} disabled={busy} onChange={event => set({ model: event.target.value })}>
          <option value="">{t('admin.newSession.followClaude')}</option>
          {models.map(m => <option key={m} value={m}>{m}</option>)}
        </select>
      </div>
      <div className="row setting">
        <div className="grow"><b id="admin-effort">{t('effort.title')}</b></div>
        <div className="admin-seg" role="radiogroup" aria-labelledby="admin-effort">
          {efforts.map(([id, label]) => <button key={id} type="button" role="radio" aria-checked={value.effort === id}
            className={value.effort === id ? 'on' : undefined} disabled={busy} onClick={() => set({ effort: id })}>{t(label)}</button>)}
        </div>
      </div>
      <div className="row setting top">
        <div className="grow"><label htmlFor="admin-instructions"><b>{t('admin.newSession.instructions')}</b></label>
          <small>{t('admin.newSession.instructionsHint')}</small></div>
        <textarea id="admin-instructions" className="tf" rows={3} maxLength={2000} value={value.instructions} disabled={busy}
          placeholder={t('admin.newSession.instructionsPlaceholder')} onChange={event => set({ instructions: event.target.value })} />
      </div>
      <div className="card-actions">
        {draft && <Button disabled={busy} onClick={() => setDraft(null)}>{t('ui.cancel')}</Button>}
        <Button type="submit" kind="primary" busy={busy} disabled={!draft}>{t('admin.settings.save')}</Button>
      </div>
    </form>
  </Card>;
}

export function SettingsPage() {
  const t = useT();
  const settings = useQuery({ queryKey: keys.settings, queryFn: read<Settings>('/settings') });
  const s = settings.data;
  return <>
    <PageHead title={t('admin.nav.settings')} hint={t('admin.settings.hint')} />
    {settings.isError && !s && <p role="alert">{t('admin.settings.failed')}</p>}
    <Card title={t('admin.connect.title')}>
      <DebuggerPort />
      {s && <IdleGate value={s.idleGateSeconds} />}
    </Card>
    {s && <NotificationSwitches s={s} />}
    {s && <NewSessionDefaults s={s} />}
  </>;
}
