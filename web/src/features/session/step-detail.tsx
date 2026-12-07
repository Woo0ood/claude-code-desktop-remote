import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { asFailure, failureText } from '../../api/errors';
import { call } from '../../api/http';
import type { StepDetail as Detail } from '../../api/types';
import { changes, type Line } from '../../domain/diff';
import { useT } from '../../i18n';
import { Pictures } from './pictures';

const MOST = 300;
function Diff({ parts }: { parts: Line[][] }) {
  const t = useT(), [all, setAll] = useState(false), total = parts.reduce((n, p) => n + p.length, 0); let left = all ? Infinity : MOST;
  return (
    <div className="df" tabIndex={0} aria-label={t('step.changes')}>
      {parts.map((p, i) => { const show = p.slice(0, Math.max(0, left)); left -= show.length; return show.length ? <div className="dh" key={i}>{show.map((l, k) => <div key={k} className={l.t === '+' ? 'dl add' : l.t === '-' ? 'dl del' : 'dl'}><i>{l.n ?? ''}</i><b aria-hidden="true">{l.t}</b><span>{l.s || ' '}</span></div>)}</div> : null; })}
      {!all && total > MOST && <button type="button" className="more" onClick={() => setAll(true)}>{t('step.allLines', { n: total })}</button>}
    </div>
  );
}
/** Everything one step did, loaded when it is opened: the log itself carries only the start of it. */
export function StepDetail({ id, tool }: { id: string; tool: string }) {
  const t = useT(), r = useQuery<Detail>({ queryKey: ['step', id, tool], staleTime: q => (q.state.data?.done ? Infinity : 2000), queryFn: ({ signal }) => call<Detail>(`/api/ext/step?id=${encodeURIComponent(id)}&tool=${encodeURIComponent(tool)}`, { signal }) }), d = r.data;
  if (!d) return <div className="sd dim" role="status">{r.isError ? failureText(asFailure(r.error), t) : t('log.loading')}</div>;
  const diff = changes(d), path = d.input.file_path ?? d.input.notebook_path, cmd = typeof d.input.command === 'string' ? d.input.command : null, other = Object.keys(d.input).length > 0 && !diff && cmd === null && !(typeof path === 'string' && Object.keys(d.input).length === 1);
  return (
    <div className="sd">
      {typeof path === 'string' && <div className="mono one dim" title={path}>{path}</div>}
      {cmd !== null && <pre className="so" tabIndex={0} aria-label={t('step.command')}>{cmd}</pre>}
      {diff && <Diff parts={diff} />}
      {other && <pre className="so" tabIndex={0} aria-label={t('step.input')}>{JSON.stringify(d.input, null, 2)}</pre>}
      {d.row && d.images ? <Pictures id={id} of={{ row: d.row, n: d.images }} /> : null}
      {d.output && !(diff && !d.error) && <pre className={d.error ? 'so bad' : 'so'} tabIndex={0} aria-label={t('log.output')}>{d.output}{d.cut ? '\n…' : ''}</pre>}
    </div>
  );
}
