import { useLayoutEffect, useRef, useState } from 'react';
import { runJob } from '../../api/jobs';
import { useLive } from '../../api/sessions';
import type { Approval, SlimSession } from '../../api/types';
import { decide } from '../../domain/approval';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { toast } from '../../ui/toast';
import { shortcut } from '../../ui/shortcut';
import { toolName } from './log-blocks';
import { Markdown } from './markdown';

type Option = { label: string; raw: string; kind: 'allow' | 'deny' };

export function ApprovalCard({ session, approval: a, pcIdle, onDenied }: { session: SlimSession; approval: Approval; pcIdle: boolean; onDenied: () => void }) {
  const t = useT(), live = useLive(), { busy, run } = useAct(), [pressed, setPressed] = useState(''), [screen, setScreen] = useState<string | null>(null), [options, setOptions] = useState<Option[] | null>(null), [why, setWhy] = useState<string | null>(null);
  const kind = screen ? 'command' : a.kind ?? 'command', plan = kind === 'plan', here = !!screen || a.allow !== false;
  const armed = useArmed(`${a.toolId}|${screen ?? ''}`), box = useRef<HTMLDivElement>(null), [whole, setWhole] = useState(false);
  // Allow only what was read: a command longer than its box has to be scrolled to its end first.
  const look = () => { const b = box.current; if (b && b.scrollTop + b.clientHeight >= b.scrollHeight - 8) setWhole(true); };
  useLayoutEffect(() => { setWhole(false); look(); }, [a.text, screen]);
  const answer = (kind: 'allow' | 'deny', name: string, o: { raw?: string; rules?: string; reason?: string; after?: () => void } = {}) => () => {
    setPressed(name);
    void run(async () => {
      await decide({ id: session.id, toolId: a.toolId, expect: screen ?? a.text, kind, ...(o.raw ? { raw: o.raw } : {}), ...(o.rules ? { rules: o.rules } : {}), ...(o.reason ? { reason: o.reason } : {}) });
      toast.show({ text: kind === 'allow' ? t('approve.allowed') : t('approve.denied') });
      await live.refresh(); o.after?.();
    }, f => {
      if (f.code === 'MISMATCH' && typeof f.data?.screen === 'string' && f.data.screen) { setScreen(f.data.screen); setOptions(null); return true; }
      if (f.code === 'CHANGED' || f.code === 'NO_PROMPT') { setScreen(null); void live.refresh(); }
      return false;
    });
  };
  const more = () => {
    setPressed('more');
    void run(async () => {
      const r = await runJob<{ permission: { options?: Option[] } | null }>('/api/permission?id=' + encodeURIComponent(session.id));
      if (r.permission?.options?.length) setOptions(r.permission.options); else toast.show({ text: pcIdle ? t('error.NO_PROMPT') : t('error.PC_IN_USE'), tone: 'error' });
    });
  };
  const label = (name: string, text: string) => (busy && pressed === name ? t('approve.busy') : text);
  const extra = options?.filter(o => o.kind === 'allow').slice(1) ?? [];
  return (
    <section className="ap" aria-label={t('approve.title')}>
      {screen ? <><h2>{t('approve.otherTitle')}</h2><p>{t('approve.otherHint')}</p><div ref={box} onScroll={look} className="cm scr" tabIndex={0}>{screen}</div></>
        : <><h2>{plan ? t('approve.plan') : kind === 'access' ? t('approve.access') : kind === 'network' ? t('approve.network') : kind === 'form' ? t('approve.form') : a.tool === 'Bash' ? t('approve.title') : t('approve.titleTool', { tool: toolName(a.tool, t) })}</h2><p>{kind === 'access' ? a.reason : (kind === 'command' || kind === 'tool') && session.folder ? t('approve.where', { folder: session.folder }) : ''}{a.risk ? ' ' + t('approve.risk') : ''}</p><div ref={box} onScroll={look} className={plan ? 'cm tx plan' : kind === 'access' || kind === 'form' ? 'cm say1' : 'cm scr'} tabIndex={0}>{plan ? <Markdown text={a.text} /> : a.text}</div>{!here && <p className="hint">{t('approve.onComputer')}</p>}{a.truncated && <p className="hint">{t('approve.cut')}</p>}</>}
      {armed && here && !whole && !(a.truncated && !screen) && <p className="hint">{t(plan ? 'approve.toEndPlan' : 'approve.toEnd')}</p>}
      {a.always && !screen && <p className="hint rule">{t('approve.alwaysHint')} <span className="mono">{a.always}</span></p>}
      {!pcIdle && !a.direct && <p className="hint">{t('approve.busyHint')}</p>}
      {why !== null && <textarea className="tf why" rows={2} autoFocus value={why} onChange={e => setWhy(e.target.value)} aria-label={plan ? t('approve.planWhat') : t('approve.whatInstead')} placeholder={plan ? t('approve.planWhat') : t('approve.whatInstead')} disabled={busy} />}
      <div className={plan ? 'kb pl1' : 'kb'}>
        {here && !(a.truncated && !screen) && <Button kind="primary" busy={busy} disabled={!armed || !whole} data-key-for="go" data-calm="1" onClick={answer('allow', 'allow', plan ? { raw: 'default' } : {})}>{label('allow', screen ? t('approve.thisOne') : plan ? t('approve.planGo') : t('approve.once'))}{!busy && <kbd aria-hidden="true">{shortcut({ primary: true, key: 'Enter' })}</kbd>}</Button>}
        {plan ? !a.truncated && <Button busy={busy} disabled={!armed || !whole} onClick={answer('allow', 'edits', { raw: 'acceptEdits' })}>{label('edits', t('approve.planEdits'))}</Button> : !here ? null : a.direct ? a.always && !a.truncated && <Button busy={busy} disabled={!armed || !whole} onClick={answer('allow', 'always', { raw: 'always', rules: a.always })}>{label('always', t('approve.always'))}</Button> : !screen && !a.truncated && (options ? extra.map(o => <Button key={o.raw} busy={busy} disabled={!armed || !whole} onClick={answer('allow', o.raw, { raw: o.raw })}>{label(o.raw, o.label)}</Button>) : <Button busy={busy} onClick={more}>{label('more', t('approve.more'))}</Button>)}
        {plan && why === null ? <Button busy={busy} disabled={!armed} onClick={() => setWhy('')}>{t('approve.planChange')}</Button> : <Button busy={busy} disabled={!armed || (why !== null && !why.trim())} onClick={answer('deny', 'deny', why?.trim() ? { reason: why.trim() } : {})}>{label('deny', screen ? t('approve.notThisOne') : plan ? t('approve.planSend') : t('approve.deny'))}</Button>}
      </div>
      {!screen && !plan && why === null && <button type="button" className="rj" disabled={busy || !armed} onClick={a.direct ? () => setWhy('') : answer('deny', 'why', { after: onDenied })}>{t('approve.denyWhy')}</button>}
    </section>
  );
}
