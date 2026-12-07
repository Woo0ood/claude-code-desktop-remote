import { useQuery } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { ApiError, asFailure, failureText } from '../../api/errors';
import { call } from '../../api/http';
import { tabKey, type Tab } from '../../domain/side';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { FileLinkSessionContext, Markdown } from '../session/markdown';
import { useCell } from '../split/cell';
import { fileName, filePath, isHTML, sentFileURL } from './file-reference';
import { focusSideCell, SideLink } from './open';

type File = { kind: 'text' | 'image' | 'dir'; path: string; bytes?: number; line?: number | null; text?: string; truncated?: boolean; dataUrl?: string; entries?: { name: string; dir: boolean }[] };
type Grant = { url: string; assets: boolean };
type Source = Extract<Tab, { kind: 'file' }>['source'];
export type PreviewCache = Map<string, { grant: Grant; source?: Source }>;
type Props = { id: string; path: string; source: Source; artifact?: boolean; sheet?: boolean; previews?: PreviewCache; active?: boolean };

const MOST = 4000, join = (a: string, b: string) => a.replace(/[\\/]$/, '') + '/' + b;

function fileURL(id: string, path: string, source: Props['source']): string {
  return source === 'sent' ? sentFileURL(id, path)
    : `/api/file?session=${encodeURIComponent(id)}&path=${encodeURIComponent(path)}`;
}

function Text({ f, id }: { f: File; id: string | null }) {
  const t = useT(), at = useRef<HTMLDivElement>(null), all = (f.text ?? '').split('\n'), from = f.line && f.line > MOST ? f.line - 200 : 0;
  // Keep the scroll within the sheet or the cell pane.
  useEffect(() => {
    const line = at.current, body = line?.closest<HTMLElement>('.bd, .sc');
    if (line && body) body.scrollTop += line.getBoundingClientRect().top - body.getBoundingClientRect().top - body.clientHeight / 3;
  }, [f.path, f.line]);
  if (/\.(md|markdown)$/i.test(f.path) && !f.line) {
    return <div className="tx">{f.truncated && <p className="hint">{t('file.tail')}</p>}
      <FileLinkSessionContext.Provider value={id}><Markdown text={f.text ?? ''} /></FileLinkSessionContext.Provider>
    </div>;
  }
  return (
    <>{f.truncated && <p className="hint">{t('file.tail')}</p>}
      <div className="fv" tabIndex={0}>{all.slice(from, from + MOST).map((s, i) => { const n = from + i + 1, on = !f.truncated && n === f.line; return <div key={n} ref={on ? at : undefined} className={on ? 'fl on' : 'fl'}><i>{f.truncated ? '' : n}</i><span>{s || ' '}</span></div>; })}</div>
      {all.length > from + MOST && <p className="hint">{t('file.cut', { n: MOST })}</p>}</>
  );
}

function Toolbar({ path, href, reload, busy, sheet }: {
  path: string; href?: string; reload: () => void; busy: boolean; sheet?: boolean;
}) {
  const t = useT();
  return <div className={sheet ? 'file-toolbar' : 'file-toolbar in-pane'}>
    {sheet ? <span className="hint mono scr" title={path}>{path}</span>
      : <span className="file-toolbar-path one" title={path}><span dir="ltr">{path}</span></span>}
    <IconButton icon="refresh" label={t('file.reload')} onClick={reload} disabled={busy} />
    {href && (sheet ? <a className="lk" href={href} target="_blank" rel="noopener noreferrer">{t('file.newWindow')}</a>
      : <IconButton icon="share" label={t('file.newWindow')} onClick={() => { window.open(href, '_blank', 'noopener,noreferrer'); }} />)}
  </div>;
}

async function headPreview(url: string, signal: AbortSignal) {
  const options = { method: 'HEAD', mode: 'same-origin', credentials: 'same-origin', cache: 'no-store', redirect: 'error' } as const;
  const timeoutMs = 15_000;
  if (typeof AbortSignal.any === 'function' && typeof AbortSignal.timeout === 'function') {
    return fetch(url, { ...options, signal: AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]) });
  }
  const controller = new AbortController();
  const abort = () => controller.abort();
  if (signal.aborted) abort();
  signal.addEventListener('abort', abort, { once: true });
  const timer = setTimeout(abort, timeoutMs);
  try {
    return await fetch(url, { ...options, signal: controller.signal });
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', abort);
  }
}

async function checkPreview(id: string, path: string, source: Source | undefined, cached: Grant | undefined, remember: (grant?: Grant) => void, signal: AbortSignal): Promise<Grant> {
  const mint = async () => {
    if (signal.aborted) throw new DOMException('Preview check aborted', 'AbortError');
    const grant = await call<Grant>('/api/preview', { body: { session: id, path, source }, signal });
    // Only accept the server's relative capability URL, including after URL normalization.
    if (typeof grant.url !== 'string' || !/^\/preview\/[0-9a-f]{32}\/[^/?#\\]+$/.test(grant.url)
        || new URL(grant.url, location.origin).pathname !== grant.url) {
      throw new Error('Invalid preview URL');
    }
    remember(grant);
    return grant;
  };
  let grant = cached ?? await mint();
  let result = await headPreview(grant.url, signal);
  const expired = (status: number) => status === 404 || status === 410;
  if (expired(result.status)) {
    remember();
    grant = await mint();
    result = await headPreview(grant.url, signal);
    if (expired(result.status)) remember();
  }
  if (!result.ok) throw new Error('Preview unavailable');
  return grant;
}

function HTMLView({ id, path, source, artifact, sheet, previews, cacheKey, active = true }: Props & { cacheKey: string }) {
  const cellKey = useCell()?.key;
  const iframe = useRef<HTMLIFrameElement>(null);
  const t = useT(), [revision, reload] = useState(0);
  const [result, setResult] = useState<{ grant?: Grant; error?: string } | null>(null);
  const mintSource = artifact ? undefined : source;
  const entry = previews?.get(cacheKey);
  const cached = useRef(entry?.source === mintSource ? entry?.grant : undefined);
  useEffect(() => {
    if (!active || !cellKey) return;
    let timer: ReturnType<typeof setTimeout>;
    const onBlur = () => {
      clearTimeout(timer);
      // Browsers may update activeElement after dispatching window blur.
      timer = setTimeout(() => {
        if (iframe.current && document.activeElement === iframe.current) focusSideCell(cellKey);
      }, 0);
    };
    window.addEventListener('blur', onBlur);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('blur', onBlur);
    };
  }, [active, cellKey]);
  useEffect(() => {
    if (!active) return;
    const ctl = new AbortController();
    const remember = (grant?: Grant) => {
      if (ctl.signal.aborted) return;
      cached.current = grant;
      if (grant) previews?.set(cacheKey, { grant, source: mintSource });
      else previews?.delete(cacheKey);
    };
    void checkPreview(id, path, mintSource, cached.current, remember, ctl.signal).then(grant => {
      if (!ctl.signal.aborted) setResult({ grant });
    }, error => {
      if (!ctl.signal.aborted) setResult({ error: error instanceof ApiError ? failureText(error.failure, t) : t('file.previewFailed') });
    });
    return () => ctl.abort();
  }, [active, id, path, mintSource, previews, cacheKey, revision, t]);

  const grant = result?.grant;
  const original = fileURL(id, source === 'sent' ? path : filePath(path), source) + (source === 'work' ? '&raw=1' : '');
  return <div className="html-file-view">
    <Toolbar path={path} href={result ? grant?.url ?? original : undefined} sheet={sheet} busy={!result} reload={() => {
      setResult(null);
      reload(n => n + 1);
    }} />
    {result?.error ? <p className="err" role="alert">{result.error}</p>
      : grant ? <>
        {grant.assets === false && <p className="hint">{t('file.previewNoAssets')}</p>}
        <iframe ref={iframe} className="file-preview" title={fileName(filePath(path))} src={grant.url}
          sandbox="allow-scripts allow-popups" referrerPolicy="no-referrer" />
      </> : <p role="status">{t('log.loading')}</p>}
  </div>;
}

function DataFileView({ id, path, source, sheet }: Props) {
  const t = useT(), here = useLocation().pathname;
  const r = useQuery({
    queryKey: ['file', id, source, path], retry: false, staleTime: 0,
    queryFn: ({ signal }) => call<File>(fileURL(id, path, source) + (source === 'sent' ? '&view=1' : ''), { signal }),
  });
  const f = r.data, bad = r.isError ? asFailure(r.error) : null;
  const rawPath = source === 'sent' ? path : f?.path ?? filePath(path);
  const raw = fileURL(id, rawPath, source) + (source === 'work' ? '&raw=1' : '');
  const offerOriginal = (bad?.code === 'UNSUPPORTED' && (sheet || source === 'sent'))
    || (bad?.code === 'TOO_LARGE' && source === 'sent');

  return <>
    {sheet ? f && <p className="hint mono scr">{f.path}</p>
      : <Toolbar path={f?.path ?? path} href={raw} reload={() => void r.refetch()} busy={r.isFetching} />}
    {bad ? <><p>{failureText(bad, t)}</p>{offerOriginal && <a className="bt" href={raw} target="_blank" rel="noopener">{t('file.original')}</a>}</>
      : !f ? <p role="status">{t('log.loading')}</p>
        : f.kind === 'image' ? <div className="big1"><img src={f.dataUrl} alt={f.path} /></div>
          : f.kind === 'dir' ? <ul className="fd1">{f.entries?.map(e => {
            const child = join(f.path, e.name);
            return <li key={e.name}><SideLink id={id} tab={{ kind: 'file', path: child, source }} replace
              phoneHref={`${here}?file=${encodeURIComponent(child)}`}>{e.name}{e.dir ? '/' : ''}</SideLink></li>;
          })}</ul>
            : <><Text f={f} id={sheet ? null : id} />{sheet && <p><a className="lk" href={raw} target="_blank" rel="noopener">{t('file.original')}</a></p>}</>}
  </>;
}

export function FileView(props: Props) {
  const { id, path, source } = props, key = tabKey({ kind: 'file', path, source });
  return isHTML(path) ? <HTMLView {...props} cacheKey={key} key={JSON.stringify([id, key, !!props.artifact])} /> : <DataFileView {...props} />;
}
