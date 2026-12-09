import { createContext, memo, useContext, useRef } from 'react';
import ReactMarkdown, { type Components } from 'react-markdown';
import { Link, useInRouterContext, useLocation, useMatch } from 'react-router';
import remarkGfm from 'remark-gfm';
import { refOf } from '../../domain/refs';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { copyText } from '../../ui/copy';
import { toast } from '../../ui/toast';
import { SideLink } from '../side/open';

export const FileLinkSessionContext = createContext<string | null>(null);

// Only these may be followed; everything else becomes plain text. Raw HTML is never parsed.
const safe = (url: string) => (refOf(url) ? url : '');
function Inside({ to, children }: { to: { file: string } | { session: string }; children?: React.ReactNode }) {
  const pathname = useLocation().pathname, session = useContext(FileLinkSessionContext);
  const here = session === null ? pathname : `/s/${encodeURIComponent(session)}`;
  const routeId = useMatch('/s/:id/*')?.params.id, id = session ?? routeId;
  if ('session' in to) return <Link to={`/s/${encodeURIComponent(to.session)}`}>{children}</Link>;
  const href = `${here}?file=${encodeURIComponent(to.file)}`;
  return id ? <SideLink id={id} tab={{ kind: 'file', path: to.file, source: 'work' }} phoneHref={href}>{children}</SideLink>
    : <Link to={href}>{children}</Link>;
}
function Out({ href, children }: { href?: string; children?: React.ReactNode }) {
  const r = refOf(href), routed = useInRouterContext();
  if (!r) return <>{children}</>;
  return 'web' in r ? <a href={r.web} target="_blank" rel="noopener noreferrer">{children}</a> : routed ? <Inside to={r}>{children}</Inside> : <>{children}</>;
}
function CodeBlock({ children }: { children?: React.ReactNode }) {
  const t = useT(), pre = useRef<HTMLPreElement>(null);
  const copy = () => void copyText((pre.current?.textContent ?? '').replace(/\n$/, '')).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed'), ...(ok ? {} : { tone: 'error' as const }) }));
  return <div className="cb"><pre ref={pre} tabIndex={0}>{children}</pre><IconButton icon="copy" label={t('copy.label')} onClick={copy} /></div>;
}
const parts: Components = {
  a: ({ href, children }) => <Out href={href}>{children}</Out>,
  // A picture from a message would tell its server when it is read, so it is a link.
  img: ({ src, alt }) => <Out href={typeof src === 'string' ? src : undefined}>{alt || (typeof src === 'string' ? src : '')}</Out>,
  table: ({ children }) => <div className="tbl" tabIndex={0}><table>{children}</table></div>,
  pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,
};
export const Markdown = memo(({ text }: { text: string }) => <ReactMarkdown remarkPlugins={[remarkGfm]} urlTransform={safe} components={parts} skipHtml>{text}</ReactMarkdown>);
