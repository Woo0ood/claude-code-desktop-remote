import type { Layout } from '../../domain/split';
import { isSplit, split } from '../../domain/split-store';
import { useWide } from '../../ui/wide';
import { useCell } from '../split/cell';

export function sessionPaneKey(layout: Layout | null, sessionId: string): string {
  const lone = !isSplit(layout) && layout?.cols[0]?.cells[0];
  return lone && lone.kind === 'session' && lone.id === sessionId ? lone.key : 'single:' + sessionId;
}

export function usePaneKey(sessionId: string): string | null {
  const wide = useWide(), cell = useCell();
  return split(({ layout }) => wide ? cell?.key ?? sessionPaneKey(layout, sessionId) : null);
}
