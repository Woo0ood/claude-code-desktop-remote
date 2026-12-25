import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useLocation, useMatch } from 'react-router';
import { call } from '../../api/http';
import { ago, limitResetTime, tokens } from '../../domain/format';
import { language } from '../../domain/prefs';
import { CLIBackend, useT, type Key } from '../../i18n';
import { Switch } from '../../ui/controls';
import { toast } from '../../ui/toast';
import { useWide } from '../../ui/wide';
import { useCell } from '../split/cell';
import { refreshUsage, useUsage, usageRefresh } from './queries';
import './usage.css';

type Context = { used: number; limit: number; breakdown: { name: string; tokens: number }[]; autoCompact: boolean; threshold?: number };
type PlanWindow = { id: string; label: string; percent: number; resetsAt: string | null };
type Plan = { windows: PlanWindow[]; readAt?: number; unavailable?: 'NO_ORGANIZATION' | 'REQUEST_FAILED' | 'DESKTOP_UNAVAILABLE' };
type ResumeAnswer = { state: { canChange: boolean; offByOwnSettings?: boolean; offByOrg?: boolean; windows: { id: string; resetMs: number | null; armed: boolean; capped?: boolean }[] } };

const RESUME = '/api/ext/usage/resume';
const percent = (n: number, lang: string) => n.toLocaleString(lang, { style: 'percent', maximumFractionDigits: 1 });
const CATEGORY_NAMES = new Map<string, Key>([
  ['messages', 'usage.category.messages'],
  ['conversation', 'usage.category.messages'],
  ['system prompt', 'usage.category.system'],
  ['system tools', 'usage.category.tools'],
  ['tools', 'usage.category.tools'],
  ['mcp tools', 'usage.category.mcp'],
  ['memory files', 'usage.category.memory'],
  ['files', 'usage.category.files'],
  ['custom agents', 'usage.category.agents'],
  ['skills', 'usage.category.skills'],
]);

export function useContextUsage(id: string, shown: boolean) {
  const refreshAfter = usageRefresh(s => s.at[id] ?? 0);
  const query = useUsage<{ context: Context | null }>(`/api/ext/usage/context?id=${encodeURIComponent(id)}`, shown, refreshAfter);
  const read = query.data?.context;
  const context = read && read.limit > 0 && !query.isError ? read : null;
  const ratio = context ? Math.max(0, Math.min(1, context.used / context.limit)) : 0;
  return { id, context, ratio, percentUsed: percent(ratio, language()), isError: query.isError, isPending: query.isPending };
}

function CompactRow({ id, context, ratio, running, compacting = false }: { id: string; context: Context; ratio: number; running: boolean; compacting?: boolean }) {
  const t = useT(), lang = language();
  const [busy, setBusy] = useState(false), [pending, setPending] = useState(false);
  const working = running || compacting;
  // A click holds the button from the request until the screen shows the compaction, which then holds it to the end;
  // a compaction that never shows releases the button after a while instead of locking it.
  useEffect(() => { if (pending && working) setPending(false); }, [pending, working]);
  useEffect(() => {
    if (!pending) return;
    const timer = setTimeout(() => setPending(false), 15000);
    return () => clearTimeout(timer);
  }, [pending]);
  if (ratio < 0.5) return null;
  const threshold = context.threshold ?? 0;
  const compact = async () => {
    if (busy || pending || working) return;
    setBusy(true);
    try {
      await call('/api/compact', { body: { id } });
      setPending(true);
      toast.show({ text: t('usage.compactStarted') });
      refreshUsage(id);
    } catch {
      toast.show({ text: t('usage.actionFailed'), tone: 'error' });
    } finally {
      setBusy(false);
    }
  };
  const active = busy || pending || compacting;
  return <div className="usage-compact-row">
    {context.autoCompact && threshold > 0 && <span className="hint">
      {threshold > context.used ? t('usage.untilCompact', { n: tokens(threshold - context.used, lang) }) : t('usage.compact')}
    </span>}
    {/* /compact sent mid-turn is only queued for after it, so it is offered only while idle. */}
    <button type="button" className="usage-compact" disabled={active || running} onClick={() => void compact()}>
      {active ? t('usage.compacting') : t('usage.compactNow')}
    </button>
  </div>;
}

export function ContextSection({ id, context, ratio, percentUsed: n, isError, isPending, running = false, compacting = false }: ReturnType<typeof useContextUsage> & { running?: boolean; compacting?: boolean }) {
  const t = useT(), lang = language(), cli = useContext(CLIBackend);
  const words = t('usage.contextPercent', { n });
  return (
    <section className="gl usage" aria-label={t('usage.context')}>
      <div className="fd">
        <h3>{t('usage.context')}</h3>
        {context && <>
          <p className="hint">{t('usage.contextTokens', { used: tokens(context.used, lang), limit: tokens(context.limit, lang), n })}</p>
          <div className="usage-meter" role="meter" aria-label={t('usage.context')} aria-valuemin={0} aria-valuemax={100} aria-valuenow={ratio * 100} aria-valuetext={words}>
            <span style={{ transform: `translateX(${ratio * 100 - 100}%)` }} />
          </div>
          {ratio > 0.8 && context.autoCompact && <p className="hint usage-hint">{t('usage.compact')}</p>}
        </>}
        {isError ? <p className="err" role="status">{t('usage.readError')}</p>
          : isPending ? <p className="hint" role="status">{t('log.loading')}</p>
            : !context && <p className="hint">{t('usage.noContext')}</p>}
      </div>
      {!!context?.breakdown?.length && <ul className="usage-list" role="list" aria-label={t('usage.breakdown')}>
        {context.breakdown.map(({ name, tokens: n }, i) => {
          const label = CATEGORY_NAMES.get(name.toLowerCase());
          return <li className="ln usage-values" key={i}><span>{label ? t(label) : name}</span><span className="num">{tokens(n, lang)}</span></li>;
        })}
      </ul>}
      {context && !cli && <CompactRow id={id} context={context} ratio={ratio} running={running} compacting={compacting} />}
    </section>
  );
}

export function PlanUsage({ summary }: { summary?: boolean }) {
  const t = useT(), lang = language(), query = useUsage<Plan>('/api/ext/usage/plan');
  const cli = useContext(CLIBackend);
  const plan = query.isSuccess ? query.data : undefined;
  const unavailable = plan?.unavailable;
  const windows = (unavailable ? [] : plan?.windows ?? [])
    .filter(w => !summary || w.id === 'five_hour' || w.id === 'seven_day');
  if (cli && (query.isError || unavailable || !windows.length)) return null;
  const now = new Date();
  const age = summary || unavailable || plan?.readAt === undefined ? null : ago(plan.readAt, t, now.getTime());
  return (
    <section className="composer-plan">
      <h3>{t('usage.plan')}</h3>
      {query.isError || unavailable === 'DESKTOP_UNAVAILABLE' ? <p className="err" role="status">{t('usage.readError')}</p>
        : query.isPending ? <p className="hint" role="status">{t('log.loading')}</p>
        : unavailable ? <p className="hint" role="status">{t(unavailable === 'NO_ORGANIZATION' ? 'usage.noOrganization' : 'usage.planReadError')}</p>
        : !windows.length && <p className="hint">{t('usage.noWindows')}</p>}
      {age && <p className="hint usage-read">{age === t('time.now') ? t('usage.updatedNow') : t('usage.updated', { age })}</p>}
      {windows.map(w => {
        const label = w.id === 'five_hour' ? t('usage.fiveHour') : w.id === 'seven_day' ? t('usage.weeklyAll') : t('usage.weeklyModel', { model: w.label.replace(/^Weekly · /, '') });
        const value = percent(w.percent / 100, lang);
        const level = w.percent === 100 ? 'full' : w.percent > 80 ? 'high' : 'normal';
        const resetMs = w.resetsAt === null ? NaN : Date.parse(w.resetsAt);
        const reset = Number.isFinite(resetMs) ? limitResetTime(resetMs, lang, now.getTime()) : null;
        const resetLabel = new Date(resetMs).toDateString() === now.toDateString() ? 'usage.resetsToday' : 'usage.resetsLater';
        return (
          <section key={w.id} className="gl usage usage-quota" aria-label={label} data-level={level}>
            <div className="fd">
              <div className="usage-quota-head"><h3>{label}</h3><span className="num usage-quota-percent">{value}</span></div>
              <div className="usage-meter" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={w.percent} aria-valuetext={value}>
                <span style={{ transform: `translateX(${Math.max(0, Math.min(w.percent, 100)) - 100}%)` }} />
              </div>
              <p className="hint usage-hint">{reset === null ? t('usage.noResetTime') : t(resetLabel, { at: reset })}</p>
            </div>
          </section>
        );
      })}
    </section>
  );
}

export function LimitResume({ id, running, lastUserAt }: { id: string; running: boolean; lastUserAt: number }) {
  const t = useT(), client = useQueryClient(), location = useLocation(), wide = useWide();
  const session = useMatch('/s/:id'), controls = useMatch('/s/:id/controls');
  const cell = useCell();
  const shown = (!!cell || location.pathname === '/' || !!session || (wide && !!controls)) && !new URLSearchParams(location.search).has('file');
  const change = useMutation({
    mutationFn: (armed: boolean) => call<ResumeAnswer>(RESUME, { body: { id, armed }, timeoutMs: 35_000 }),
    networkMode: 'always',
    onSuccess: async answer => {
      await client.cancelQueries({ queryKey: ['usage', RESUME], exact: true });
      client.setQueryData(['usage', RESUME], answer);
    },
  });
  const wasRunning = useRef(running);
  const [idleSince, setIdleSince] = useState(0);
  const query = useUsage<ResumeAnswer>(RESUME, shown && !change.isPending, idleSince);
  const { dataUpdatedAt, errorUpdatedAt } = query;
  useLayoutEffect(() => {
    if (wasRunning.current && !running) {
      setIdleSince(Math.max(Date.now(), dataUpdatedAt + 1, errorUpdatedAt + 1));
    }
    wasRunning.current = running;
  }, [running, dataUpdatedAt, errorUpdatedAt]);
  const { state } = query.data ?? {};
  const fresh = !running && dataUpdatedAt >= Math.max(lastUserAt, idleSince);
  const waiting = fresh ? state?.windows.find(w => w.id === id) : undefined;
  if ((cell && !shown) || (!waiting && !query.isError && !change.isError)) return null;
  const reset = waiting?.resetMs;
  const offReason = state?.offByOrg ? 'usage.continueOffByOrg'
    : state?.offByOwnSettings ? 'usage.continueOffByOwnSettings' : null;
  return (
    <div className="usage-resume">
      {waiting && <>
        <p role="status">{reset == null ? t('usage.waiting') : t('usage.waitingUntil', { at: limitResetTime(reset, language()) })}</p>
        {offReason && <p className="hint">{t(offReason)}</p>}
        {waiting.capped && <p className="hint">{t('usage.continueCapped')}</p>}
        {!offReason && !waiting.capped && <>
          <div className="usage-switch">
            <span>{t('usage.continue')}</span>
            <Switch label={t('usage.continue')} on={waiting.armed} disabled={change.isPending || !state?.canChange} onChange={armed => change.mutate(armed)} />
          </div>
          <p className="hint">{t(state?.canChange ? 'usage.continueScope' : 'usage.continueOnComputer')}</p>
        </>}
      </>}
      {query.isError && <p className="err" role="status">{t('usage.resumeReadError')}</p>}
      {change.isError && <p className="err" role="alert">{t('usage.resumeWriteError')}</p>}
    </div>
  );
}
