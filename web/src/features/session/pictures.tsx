import { useState } from 'react';
import { imageUrl } from '../../api/extras';
import { useT } from '../../i18n';
import { Sheet } from '../../ui/sheet';

/** One picture, small; a tap shows it as large as the screen allows. */
export function Picture({ src, name, onOpen }: { src: string; name?: string; onOpen?: () => void }) {
  const t = useT(), [open, setOpen] = useState(false), [gone, setGone] = useState(false), alt = name ?? t('pic.alt');
  if (gone) return <span className="dim">{t('pic.gone')}</span>;
  return (
    <>
      <button type="button" className="pic" aria-label={name ? t('pic.openNamed', { name }) : t('pic.open')} onClick={onOpen ?? (() => setOpen(true))}><img src={src} alt={alt} loading="lazy" decoding="async" onError={() => setGone(true)} /></button>
      <Sheet open={open} onClose={() => setOpen(false)} title={alt} full wide><div className="big1"><img src={src} alt={alt} /></div></Sheet>
    </>
  );
}
export const Pictures = ({ id, of }: { id: string; of: { row: string; n: number } }) => <div className="pics">{Array.from({ length: of.n }, (_, i) => <Picture key={i} src={imageUrl(id, of.row, i)} />)}</div>;
