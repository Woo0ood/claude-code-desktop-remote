import { useEffect, useState } from 'react';
import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';
import { runJob } from '../../api/jobs';
import { useModels } from '../../api/models';
import { patchSession } from '../../api/sessions';
import type { SlimSession } from '../../api/types';
import { EFFORTS, effortName, fromClaude, type Effort } from '../../domain/effort';
import { modelLabel } from '../../domain/format';
import { useT, type Key } from '../../i18n';
import { useAct } from '../../ui/act';
import { Options, Switch } from '../../ui/controls';
import { useModelOptions } from './model-pick';
import { toast } from '../../ui/toast';

type Settings = Pick<SlimSession, 'model' | 'effort'>;
const FAST = ['fast'] as const;

export function useSessionModel(id: string, settings: Settings | null) {
  const t = useT(), q = useQueryClient(), modelAction = useAct(), effortAction = useAct();
  const { labels } = useModels();
  const [nextModel, setNextModel] = useState<string | null>(null);
  const [nextEffort, setNextEffort] = useState<Effort | null>(null);
  const reportedModel = settings?.model ?? null, reportedEffort = settings?.effort;
  const model = nextModel ?? modelLabel(reportedModel, labels), effort = nextEffort ?? fromClaude(reportedEffort);
  useEffect(() => setNextModel(null), [reportedModel]);
  useEffect(() => setNextEffort(null), [reportedEffort]);

  const pickModel = (name: string) => {
    if (name === model) return;
    void modelAction.run(async () => {
      setNextModel(name);
      try {
        const result = await runJob<{ pending?: boolean }>('/api/model', { id, model: name });
        toast.show({ text: t(result.pending ? 'model.next' : 'model.done', { name }) });
        if (!result.pending) patchSession(q, id, { model: name });
      } catch (error) { setNextModel(null); throw error; }
    });
  };
  const pickEffort = (value: Effort) => {
    if (value === effort) return;
    void effortAction.run(async () => {
      setNextEffort(value);
      try {
        await runJob('/api/effort', { id, effort: value });
        patchSession(q, id, { effort: value });
      } catch (error) { setNextEffort(null); throw error; }
    });
  };
  const fastMode = useFastMode(id, !!settings);
  return {
    model, effort, pickModel, pickEffort, ...fastMode,
    modelBusy: modelAction.busy, effortBusy: effortAction.busy,
  };
}

// The server can borrow a live session handle when no session has been started here.
type FastStatus = { on?: boolean; loaded?: boolean; blocked?: boolean; reason?: string | null };

const fastReasons: Partial<Record<string, Key>> = {
  free: 'fast.paid',
  preference: 'fast.organization',
  extra_usage_disabled: 'fast.credits',
  network_error: 'fast.network',
  not_first_party: 'fast.provider',
  disabled_by_env: 'fast.environment',
  model_not_allowed: 'fast.model',
};

export function useFastMode(id?: string, enabled = true) {
  const q = useQueryClient(), fastAction = useAct();
  const fast = useQuery({ queryKey: FAST, enabled, queryFn: ({ signal }) => call<FastStatus>('/api/fast', { signal }) }).data;
  const fastPending = useIsMutating({ mutationKey: FAST }) > 0;
  const { mutateAsync } = useMutation({
    mutationKey: FAST,
    mutationFn: (on: boolean) => runJob('/api/fast', { id, fast: on }),
    onSettled: () => q.invalidateQueries({ queryKey: FAST }),
    networkMode: 'always',
  });
  const setFast = (on: boolean) => {
    if (q.isMutating({ mutationKey: FAST })) return;
    void fastAction.run(async () => { await mutateAsync(on); });
  };

  return { setFast, fast, fastDisabled: fastPending || !fast || fast.loaded === false || !!fast.blocked };
}

export function SessionModelOptions({ model, effort, pickModel, pickEffort, setFast, fast, modelBusy, effortBusy, fastDisabled, levels = EFFORTS }: ReturnType<typeof useSessionModel> & { levels?: readonly Effort[] }) {
  const t = useT(), { names, more, setAll } = useModelOptions(model);
  const reason = fast?.reason;
  let fastHint = t('fast.scope');
  if (fast?.blocked) {
    const key = reason && Object.hasOwn(fastReasons, reason) ? fastReasons[reason] : undefined;
    fastHint = key ? t(key) : reason && reason !== 'unknown' ? t('fast.blockedReason', { reason }) : t('fast.blocked');
  }
  return (
    <>
      <section className="composer-model-options" aria-busy={modelBusy || undefined}>
        <h3>{t('model.title')}</h3>
        {names.length > 0
          ? <Options list label={t('model.title')} value={model} options={names.map(name => ({ id: name, name }))} onPick={pickModel} disabled={modelBusy} />
          : <p className="hint">{t('model.unknown')}</p>}
        {more && <button type="button" className="composer-all-models" onClick={() => setAll(true)}>{t('model.all')}</button>}
      </section>
      <section className="composer-effort" aria-busy={effortBusy || undefined}>
        <h3>{t('effort.title')}</h3>
        <Options label={t('effort.title')} value={effort} options={levels.map(id => ({ id, name: effortName(id, t) }))} onPick={pickEffort} disabled={effortBusy} />
      </section>
      <section className="composer-fast">
        <div><h3>{t('fast.title')}</h3><p className="hint">{fastHint}</p></div>
        <Switch label={t('fast.title')} on={!!fast?.on} disabled={fastDisabled} onChange={setFast} />
      </section>
    </>
  );
}
