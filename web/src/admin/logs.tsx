import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useT } from '../i18n';
import { copyText } from '../ui/copy';
import { toast } from '../ui/toast';
import { keys, read, type LogLine } from './api';
import { Ic, PageHead, Problem } from './ui';

const levels = [['', 'admin.logs.all'], ['warn', 'admin.logs.warn'], ['error', 'admin.logs.error']] as const;
const clock = (at: string) => new Date(at).toLocaleTimeString(undefined, { hour12: false });

export function LogsPage() {
  const t = useT();
  const [level, setLevel] = useState('');
  const [query, setQuery] = useState('');
  const [paused, setPaused] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const q = query.trim();
  const logs = useQuery({
    queryKey: keys.logs(level, q), queryFn: read<{ lines: LogLine[] }>('/logs?' + new URLSearchParams({ level, q }).toString()),
    refetchInterval: paused ? false : 2000, placeholderData: previous => previous,
  });
  const lines = logs.data?.lines ?? [];

  useEffect(() => {
    if (!paused && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines.length, paused]);

  return <div className="col">
    <PageHead title={t('admin.nav.logs')} hint={t('admin.logs.hint')} />
    {logs.isError && !logs.data && <Problem text={t('admin.logs.failed')} retry={() => void logs.refetch()} />}
    <div className="panel logs">
      <div className="toolbar">
        <span className="segmented" role="radiogroup" aria-label={t('admin.logs.level')}>
          {levels.map(([id, label]) => <button key={id} type="button" role="radio" aria-checked={level === id}
            className={level === id ? 'on' : undefined} onClick={() => setLevel(id)}>{t(label)}</button>)}
        </span>
        <input className="field" type="search" placeholder={t('admin.logs.search')} aria-label={t('admin.logs.search')}
          value={query} onChange={event => setQuery(event.target.value)} />
        <span className="grow" />
        <button type="button" className="bt g" onClick={() => setPaused(!paused)}>{t(paused ? 'admin.logs.resume' : 'admin.logs.pause')}</button>
        <button type="button" className="bt" onClick={() => void copyText(lines.map(l => `${clock(l.at)} ${l.text}`).join('\n'))
          .then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed') }))}><Ic name="copy" />{t('admin.logs.copy')}</button>
      </div>
      <div className="admin-log" ref={box} role="log" aria-live="off">
        {logs.data && lines.length === 0 && <p className="log-empty">{t(q || level ? 'admin.logs.empty' : 'admin.logs.none')}</p>}
        {lines.map((l, i) => <div key={i} className={'log-line ' + l.level}><time>{clock(l.at)}</time>{l.text}</div>)}
      </div>
    </div>
  </div>;
}
