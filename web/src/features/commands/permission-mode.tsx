import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { extrasKey } from '../../api/extras';
import { call } from '../../api/http';
import type { Extras, PermissionMode } from '../../api/types';
import { useT, type Key, type T } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { Options } from '../../ui/controls';

const MODES = [
  { id: 'default', label: 'cmd.mode.default', chip: 'cmd.mode.default.chip', about: 'cmd.mode.default.about' },
  { id: 'acceptEdits', label: 'cmd.mode.acceptEdits', chip: 'cmd.mode.acceptEdits.chip', about: 'cmd.mode.acceptEdits.about' },
  { id: 'plan', label: 'cmd.mode.plan', chip: 'cmd.mode.plan.chip', about: 'cmd.mode.plan.about' },
  { id: 'bypassPermissions', label: 'cmd.mode.bypassPermissions', chip: 'cmd.mode.bypassPermissions.chip', about: 'cmd.mode.bypassPermissions.about' },
] as const;
export type PickableMode = typeof MODES[number]['id'];
const SUBTITLE: Record<Exclude<PermissionMode, 'default'>, Key> = {
  acceptEdits: 'cmd.mode.acceptEdits.short',
  plan: 'cmd.mode.plan.short',
  bypassPermissions: 'cmd.mode.bypassPermissions.short',
  dontAsk: 'cmd.mode.dontAsk.short',
  auto: 'cmd.mode.auto.short',
};

export function modeSubtitle(mode: PermissionMode | null | undefined, t: T) {
  return mode && mode !== 'default' ? t(SUBTITLE[mode]) : null;
}

export function usePermissionMode(id: string, mode: PermissionMode | null | undefined) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct();
  const [error, setError] = useState<'cmd.mode.refused' | 'cmd.mode.failed' | null>(null);
  const change = (next: PickableMode, confirm?: PickableMode): void => void run(async () => {
    setError(null);
    const key = extrasKey(id);
    const result = await call<{ accepted: boolean; permissionMode: PermissionMode | null }>('/api/ext/mode', { body: { id, mode: next, confirm } });
    if (!result.accepted) { setError('cmd.mode.refused'); return; }
    // A read started before the change can still carry the earlier mode.
    await q.cancelQueries({ queryKey: key });
    q.setQueryData<Extras>(key, extra => ({ plan: [], prs: [], chips: [], ...extra, permissionMode: result.permissionMode }));
  }, () => { setError('cmd.mode.failed'); return true; });

  return { ...describePermissionMode(mode, t), busy, error, change, clearError: () => setError(null) };
}

export function describePermissionMode(mode: PermissionMode | null | undefined, t: T) {
  const selected = MODES.find(option => option.id === mode);
  const reported = modeSubtitle(mode, t);
  return {
    selected: selected?.id ?? null, reported, loading: mode === undefined,
    danger: mode === 'bypassPermissions', name: selected ? t(selected.label) : reported,
    shortName: selected ? t(selected.chip) : reported,
  };
}

export function PermissionModeOptions({ selected, reported, loading, busy, error, change, clearError }: ReturnType<typeof usePermissionMode>) {
  const t = useT(), [confirm, setConfirm] = useState(false);
  const pick = (mode: PickableMode) => {
    if (mode === selected) return;
    if (mode !== 'bypassPermissions') { change(mode); return; }
    clearError();
    setConfirm(true);
  };

  return (
    <div className="composer-permissions" aria-busy={busy || undefined}>
      <h3>{t('cmd.mode.title')}</h3>
      {loading && <p className="hint" role="status">{t('cmd.mode.loading')}</p>}
      {!loading && !selected && <p className="hint">{reported ? t('cmd.mode.current', { mode: reported }) : t('cmd.mode.unavailable')}</p>}
      <Options list label={t('cmd.mode.title')} value={selected} onPick={pick} disabled={loading || busy || confirm}
        options={MODES.map(({ id, label, about }) => ({ id, name: t(label), description: t(about) }))} />
      {confirm && <div className="composer-confirm">
        <p>{t('cmd.mode.confirm')}</p>
        <div className="ac">
          <Button autoFocus onClick={() => setConfirm(false)}>{t('ui.cancel')}</Button>
          <Button kind="danger" onClick={() => { setConfirm(false); change('bypassPermissions', 'bypassPermissions'); }}>{t('cmd.mode.bypassPermissions')}</Button>
        </div>
      </div>}
      {busy && <p className="hint" role="status">{t('cmd.mode.changing')}</p>}
      {error && <p className="err" role="alert">{t(error)}</p>}
    </div>
  );
}
