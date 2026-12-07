import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useT } from '../i18n';
import { Button } from '../ui/button';
import { copyText } from '../ui/copy';
import { toast } from '../ui/toast';
import { keys, read, type LogLine } from './api';
import { Card, PageHead } from './shell';

const levels = [['', 'admin.logs.all'], ['warn', 'admin.logs.warn'], ['error', 'admin.logs.error']] as const;
const clock = (at: string) => new Date(at).toLocaleTimeString(undefined, { hour12: false });

export function LogsPage() {
  const t = useT();
  const [level, setLevel] = useState('');
  const [query, setQuery] = useState('');
  const [paused, setPaused] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const params = new URLSearchParams({ level, q: query.trim() }).toString();
  const logs = useQuery({
    queryKey: keys.logs(level, query.trim()), queryFn: read<{ lines: LogLine[] }>('/logs?' + params),
    refetchInterval: paused ? false : 2000, placeholderData: previous => previous,
  });
  const lines = logs.data?.lines ?? [];

  useEffect(() => {
    if (!paused && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines.length, paused]);

  return <>
    <PageHead title={t('admin.nav.logs')} hint={t('admin.logs.hint')} />
    <Card className="logs-card">
      <div className="toolbar">
        <div className="admin-seg" role="radiogroup" aria-label={t('admin.logs.level')}>
          {levels.map(([id, label]) => <button key={id} type="button" role="radio" aria-checked={level === id}
            className={level === id ? 'on' : undefined} onClick={() => setLevel(id)}>{t(label)}</button>)}
        </div>
        <input className="tf search" type="search" placeholder={t('admin.logs.search')} aria-label={t('admin.logs.search')}
          value={query} onChange={event => setQuery(event.target.value)} />
        <span className="grow" />
        <Button onClick={() => void copyText(lines.map(l => `${clock(l.at)} ${l.text}`).join('\n'))
          .then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed') }))}>{t('admin.logs.copy')}</Button>
        <Button onClick={() => setPaused(!paused)}>{t(paused ? 'admin.logs.resume' : 'admin.logs.pause')}</Button>
      </div>
      <div className="admin-log" ref={box} role="log" aria-live="off">
        {logs.isError && !logs.data && <p role="alert">{t('admin.logs.failed')}</p>}
        {logs.data && lines.length === 0 && <p className="card-note">{t('admin.logs.empty')}</p>}
        {lines.map((l, i) => <div key={i} className={'log-line ' + l.level}><time>{clock(l.at)}</time>{l.text}</div>)}
      </div>
    </Card>
  </>;
}
