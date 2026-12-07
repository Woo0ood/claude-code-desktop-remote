import { useState } from 'react';
import type { Zone } from '../../domain/split';
import { useT } from '../../i18n';
import { toast } from '../../ui/toast';
import { applyDrop, canDrop, dropLabel, dropZone, endSplitDrag, splitDrag, type DropTarget, type SplitDrag } from './drag';

export function DropOverlay({ target }: { target: DropTarget }) {
  const drag = splitDrag(s => s.active);
  return drag ? <DropZone target={target} drag={drag} /> : null;
}

function DropZone({ target, drag }: { target: DropTarget; drag: SplitDrag }) {
  const t = useT(), [zone, setZone] = useState<Zone | null>(null);
  return <div className="split-drop" data-zone={zone ?? undefined} aria-hidden="true"
    onDragOver={e => {
      if (!canDrop(e, drag, target)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = drag.effect;
      setZone(dropZone(e, drag, target));
    }}
    onDragLeave={e => {
      if (!(e.relatedTarget instanceof Node) || !e.currentTarget.contains(e.relatedTarget)) setZone(null);
    }}
    onDrop={e => {
      if (!canDrop(e, drag, target)) return;
      e.preventDefault();
      endSplitDrag();
      if (!applyDrop(e, drag, target)) toast.show({ text: t('split.full') });
    }}>
    {zone && <div className="split-drop-preview">{t(dropLabel(drag, zone === 'center'))}</div>}
  </div>;
}
