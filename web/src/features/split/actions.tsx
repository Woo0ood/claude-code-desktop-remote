import { open, place, type Cell, type Layout } from '../../domain/split';
import { isSplit, split } from '../../domain/split-store';
import { useT } from '../../i18n';
import { MenuItem, MenuSub } from '../../ui/menu';
import { toast } from '../../ui/toast';

type Side = 'right' | 'below';

// The desktop landing page can show a different session from the saved lone cell.
export function alignSingleSession(layout: Layout, current: string | null) {
  return current && !isSplit(layout) ? place(layout, current) : layout;
}

export function actOnSplit(current: string | null, action: (layout: Layout, cols: number) => Layout | 'full') {
  const { layout, reset, cols, act } = split.getState();
  if (!layout && current) reset(current);
  return act(l => action(alignSingleSession(l, current), cols));
}

export function openSplit(current: string | null, cell: Cell, where: Side, full: string) {
  if (!actOnSplit(current, (l, cols) => open(l, cell, where, cols))) toast.show({ text: full });
}

export function OpenSplitItems({ onOpen }: { onOpen: (side: Side) => void }) {
  const t = useT();
  return <MenuSub label={t('split.openInSplit')}>
    <MenuItem onPick={() => onOpen('right')}>{t('split.openRight')}</MenuItem>
    <MenuItem onPick={() => onOpen('below')}>{t('split.openBelow')}</MenuItem>
  </MenuSub>;
}
