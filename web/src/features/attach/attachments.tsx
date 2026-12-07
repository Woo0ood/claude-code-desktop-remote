import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { Icon } from '../../ui/icon';
import { Menu, MenuItem } from '../../ui/menu';
import { isPicture, type UploadProblem } from './upload';
import type { useAttachments } from './use-attachments';
import './attach.css';

type Draft = ReturnType<typeof useAttachments>;

export function AttachPicker({ add, busy, onOpen }: Pick<Draft, 'add' | 'busy'> & { onOpen?: () => void }) {
  const t = useT(), photo = useRef<HTMLInputElement>(null), file = useRef<HTMLInputElement>(null);
  const picked = (e: ChangeEvent<HTMLInputElement>) => {
    add(Array.from(e.currentTarget.files ?? []));
    e.currentTarget.value = '';
  };
  return <>
    <Menu onOpen={onOpen} label={t('attach.add')} align="start" trigger={<button type="button" className="attach-add" aria-label={t('attach.add')} disabled={busy}><Icon name="plus" /></button>}>
      <MenuItem onPick={() => photo.current?.click()}>{t('attach.photo')}</MenuItem>
      <MenuItem icon="file" onPick={() => file.current?.click()}>{t('attach.file')}</MenuItem>
    </Menu>
    <input ref={photo} type="file" accept="image/*" multiple hidden aria-label={t('attach.photo')} onChange={picked} />
    <input ref={file} type="file" multiple hidden aria-label={t('attach.file')} onChange={picked} />
  </>;
}

function Thumbnail({ file }: { file: File }) {
  const [src, setSrc] = useState<string>();
  useEffect(() => {
    if (!isPicture(file) || typeof URL.createObjectURL !== 'function') return;
    const url = URL.createObjectURL(file);
    setSrc(url);
    return () => URL.revokeObjectURL(url);
  }, [file]);
  return src ? <img className="attach-thumb" src={src} alt={''} onError={() => setSrc(undefined)} /> : <Icon name="file" />;
}

function size(bytes: number) {
  const [value, unit] = bytes >= 1048576 ? [bytes / 1048576, 'megabyte'] : bytes >= 1024 ? [bytes / 1024, 'kilobyte'] : [bytes, 'byte'];
  return new Intl.NumberFormat(language(), { style: 'unit', unit, unitDisplay: 'short', maximumFractionDigits: 1 }).format(value);
}

const problemKey = {
  offline: 'attach.offline',
  timeout: 'attach.timeout',
  size: 'attach.size',
  failed: 'attach.failed',
  unpaired: 'attach.unpaired',
} as const satisfies Record<UploadProblem, string>;

export function AttachmentChips({ files, busy, online, notice, remove }: Pick<Draft, 'files' | 'busy' | 'online' | 'notice' | 'remove'>) {
  const t = useT();
  if (!files.length && !notice) return null;
  const error = notice && (notice.problem !== 'offline' || online) && t(problemKey[notice.problem], { name: notice.name });
  return <div className="attach-drafts">
    {files.length > 0 && <ul role="list" aria-label={t('attach.list')} className="attach-strip">
      {files.map(({ file, id, percent, path }) =>
        <li key={id} className="attach-chip">
          <Thumbnail file={file} />
          <div className="grow">
            <div className="one" title={file.name}>{file.name}</div>
            <div className="dim attach-detail">{size(file.size)}{path && <span> · {t('attach.uploaded')}</span>}</div>
            {percent !== undefined && <>
              <progress aria-label={t('attach.uploading', { name: file.name })} value={percent} max={100} />
              <span className="attach-percent dim">{percent}%</span>
            </>}
          </div>
          <IconButton icon="x" label={t('attach.remove', { name: file.name })} disabled={busy} onClick={() => remove(id)} />
        </li>
      )}
    </ul>}
    {!online && files.length > 0 && <p className="hint" role="status">{t('attach.offline')}</p>}
    {error && <p className="err" role="alert">{error}</p>}
  </div>;
}
