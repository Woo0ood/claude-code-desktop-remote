import { useQuery } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { SideLink } from '../side/open';
import { asFailure, failureText } from '../../api/errors';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { language } from '../../domain/prefs';
import { useT, type Key } from '../../i18n';
import { Button } from '../../ui/button';
import { Icon } from '../../ui/icon';
import './files.css';

type Entry = {
  name: string; kind: 'folder' | 'file'; path: string; size: number | null; modified: number | null; viewerPath: string | null;
};
const folders = new Map<string, string>();
const failures: Partial<Record<string, Key>> = { FILES_SCOPE: 'files.scope', FILES_NO_FOLDER: 'files.noFolder', FILES_UNAVAILABLE: 'files.failed' };

function fileSize(bytes: number): string {
  const units = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte'];
  let value = bytes, unit = 0;
  while (value >= 1000 && unit < units.length - 1) { value /= 1000; unit++; }
  return new Intl.NumberFormat(language(), { style: 'unit', unit: units[unit], unitDisplay: 'short', maximumFractionDigits: 1 }).format(value);
}

export function Files({ s }: { s: SlimSession }) {
  const t = useT(), [dir, setDir] = useState(() => folders.get(s.id) ?? ''), [hidden, setHidden] = useState(false);
  const top = useRef<HTMLDivElement>(null);
  const result = useQuery({
    queryKey: ['session-files', s.id, s.cwd, dir], enabled: !!s.cwd, retry: false,
    queryFn: ({ signal }) => call<{ entries: Entry[] }>('/api/ext/files?' + new URLSearchParams({ id: s.id, path: dir }), { signal }),
  });
  const go = (path: string) => {
    folders.set(s.id, path);
    setDir(path);
    const body = top.current?.closest('.bd, .sc');
    if (body) body.scrollTop = 0;
  };
  if (!s.cwd) return <p className="hint">{t('files.noFolder')}</p>;

  const parts = dir ? dir.split('/') : [], crumbs = [s.folder || t('files.root'), ...parts];
  const entries = result.data?.entries ?? [];
  const hasHidden = entries.some(e => e.name.startsWith('.'));
  const visible = entries.filter(e => hidden || !e.name.startsWith('.')).sort((a, b) =>
    a.kind === b.kind ? a.name.localeCompare(b.name, language(), { numeric: true }) : a.kind === 'folder' ? -1 : 1);
  const failure = result.isError ? asFailure(result.error) : null;
  const reason = failure?.code ? failures[failure.code] : undefined;

  return <div className="session-files" ref={top}>
    <div className="files-top">
      <nav aria-label={t('files.breadcrumbs')}>
        <ol role="list">{crumbs.map((name, i) => {
          const path = parts.slice(0, i).join('/');
          return <li key={path}>
            {i > 0 && <Icon name="cv" small />}
            {i === parts.length ? <span aria-current="location">{name}</span> : <button type="button" onClick={() => go(path)}>{name}</button>}
          </li>;
        })}</ol>
      </nav>
      {hasHidden && <Button small onClick={() => setHidden(!hidden)}>{t(hidden ? 'files.hideHidden' : 'files.showHidden')}</Button>}
    </div>
    {result.isPending ? <p className="hint" role="status">{t('files.loading')}</p>
      : failure ? <div><p className="err" role="alert">{reason ? t(reason) : failureText(failure, t)}</p><Button small onClick={() => void result.refetch()}>{t('ui.retry')}</Button></div>
        : !visible.length ? <p className="hint" role="status">{t(hasHidden ? 'files.onlyHidden' : 'files.empty')}</p>
          : <ul className="gl" role="list" aria-label={t('files.entries')}>{visible.map(entry => {
            const folder = entry.kind === 'folder';
            const label = <><Icon name={folder ? 'dir' : 'file'} /><span className="grow one">{entry.name}</span>
              {entry.size !== null && <span className="val num">{fileSize(entry.size)}</span>}</>;
            return <li key={entry.path}>{folder ? <button type="button" className="ln" onClick={() => go(entry.path)}>{label}<Icon name="cv" small /></button>
              : entry.viewerPath ? <SideLink className="ln" id={s.id} tab={{ kind: 'file', source: 'work', path: entry.viewerPath }}>{label}</SideLink>
                : <div className="ln">{label}<span className="val">{t('files.previewUnavailable')}</span></div>}</li>;
          })}</ul>}
  </div>;
}
