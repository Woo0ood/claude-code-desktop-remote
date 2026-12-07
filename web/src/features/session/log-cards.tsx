import { useEffect, useRef, useState } from 'react';
import type { Block } from '../../domain/blocks';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';
import { Icon } from '../../ui/icon';
import { Sheet } from '../../ui/sheet';
import { canViewSent, fileName, filePath, sentFileURL } from '../side/file-reference';
import { SideLink, useSideOpen } from '../side/open';
import { Picture } from './pictures';
import './log-cards.css';

type Of<K extends Block['k']> = Extract<Block, { k: K }>;

function externalLink(value: unknown): string | null {
  if (typeof value !== 'string' || value.length > 4096 || !/^https?:\/\/[^/?#\\]/i.test(value) || /[\s\p{Cc}\\]/u.test(value)) return null;
  try {
    return new URL(value).href;
  } catch {
    return null;
  }
}

export function Files({ b, id }: { b: Of<'files'>; id: string }) {
  const t = useT(), open = useSideOpen();
  return <div className="cd fls">
    {b.caption && <p>{b.caption}</p>}
    {b.files.map(path => {
      const name = fileName(filePath(path)), url = sentFileURL(id, path);
      const tab = { kind: 'file', path, source: 'sent' } as const;
      if (/\.(png|jpe?g|gif|webp)$/i.test(name)) {
        return <Picture key={path} src={url} name={name}
          onOpen={open ? () => open(id, tab) : undefined} />;
      }
      const label = <><span className="grow one">{name}<small>{t('file.sent')}</small></span><Icon name="cv" small /></>;
      return canViewSent(path) ? <SideLink key={path} className="ln" id={id} tab={tab}>{label}</SideLink>
        : <a key={path} className="ln" href={url} target="_blank" rel="noopener">{label}</a>;
    })}
  </div>;
}

export function Page({ b, id }: { b: Of<'page'>; id: string }) {
  const t = useT(), status = t(b.url ? 'page.published' : 'page.publishing');
  const in1 = <span className="grow one">{b.title || status}{b.title && <small>{status}</small>}</span>;
  return <div className="cd fls">{b.url ? <a className="ln" href={b.url} target="_blank" rel="noopener noreferrer">{in1}<Icon name="cv" small /></a>
    : b.path ? <SideLink id={id} className="ln" tab={{ kind: 'file', source: 'work', path: b.path, artifact: true }}>{in1}<Icon name="cv" small /></SideLink>
      : <div className="ln">{in1}</div>}</div>;
}
/** A drawing made by Claude. It runs in a box of its own, and only once it is opened. */
export function Widget({ b, id, onPrompt }: { b: Of<'widget'>; id: string; onPrompt?: (text: string) => void }) {
  const t = useT(), [open, setOpen] = useState(false), dark = document.documentElement.classList.contains('dark'), frame = useRef<HTMLIFrameElement>(null), [tall, setTall] = useState(0);
  const [link, setLink] = useState<string | null>(null);
  useEffect(() => {
    if (!open) return;
    const on = ({ source, data }: MessageEvent) => {
      if (!source || source !== frame.current?.contentWindow || !data || typeof data !== 'object') return;
      const { ccdrTall, type, text, url } = data as { ccdrTall?: unknown; type?: unknown; text?: unknown; url?: unknown };
      if (typeof ccdrTall === 'number' && Number.isFinite(ccdrTall)) setTall(Math.min(Math.max(Math.ceil(ccdrTall), 60), 1600));
      if (type === 'ccdr:sendPrompt' && typeof text === 'string' && text.length <= 10000 && text.trim() &&
          navigator.userActivation?.isActive !== false) onPrompt?.(text);
      if (type === 'ccdr:openLink') {
        const href = externalLink(url);
        if (href) {
          // Keep the destination stable while the user reviews it.
          setLink(current => current ?? href);
        }
      }
    };
    window.addEventListener('message', on);
    return () => window.removeEventListener('message', on);
  }, [open, onPrompt]);
  const closeLink = () => setLink(null);
  return (
    <div className="cd fls">
      <button type="button" className="ln" aria-expanded={open} onClick={() => setOpen(!open)}><span className="grow one">{b.title}<small>{t('widget.hint')}</small></span><Icon name="cv" small /></button>
      {open && <iframe ref={frame} className="wg" style={tall ? { height: tall } : undefined} title={b.title} sandbox="allow-scripts" src={`/api/ext/widget?id=${encodeURIComponent(id)}&tool=${encodeURIComponent(b.tool)}&theme=${dark ? 'dark' : 'light'}`} />}
      {open && <Sheet open={link !== null} onClose={closeLink} title={t('widget.linkTitle')}>
        <div className="widget-link-confirm">
          <p dir="ltr">{link}</p>
          <div className="ac">
            <Button onClick={closeLink}>{t('ui.cancel')}</Button>
            <Button kind="primary" onClick={() => { if (link) window.open(link, '_blank', 'noopener,noreferrer'); closeLink(); }}>{t('widget.openLink')}</Button>
          </div>
        </div>
      </Sheet>}
    </div>
  );
}
