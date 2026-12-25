import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { transcriptKey, type Loaded } from '../../api/transcript';
import type { SlimSession } from '../../api/types';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { Sheet } from '../../ui/sheet';
import { Rename } from '../controls/rename';

/** Names a side chat from its header. Claude seldom names a btw child, so the first prompt stands in until
 *  the person writes a name here; the new name lands on the side chat list and its header at once. */
export function RenameSideChat({ s }: { s: SlimSession }) {
  const t = useT(), q = useQueryClient(), [open, setOpen] = useState(false);
  const unnamed = !s.title || s.title === '(untitled)' || s.title === t('new.title');
  const saved = (title: string) => {
    // A side chat too new for the session list is read from the transcript meta.
    q.setQueryData<Loaded>(transcriptKey(s.id), old => old?.meta ? { ...old, meta: { ...old.meta, title } } : old);
    void q.invalidateQueries({ queryKey: ['sidechats'] });
  };
  return <>
    <IconButton icon="pen" label={t('rename.title')} onClick={() => setOpen(true)} />
    <Sheet open={open} onClose={() => setOpen(false)} title={t('rename.title')}>
      <Rename s={s} initial={unnamed ? '' : s.title} onDone={() => setOpen(false)} onSaved={saved} />
    </Sheet>
  </>;
}
