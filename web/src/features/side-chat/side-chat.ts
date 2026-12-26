import { useCallback } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { starting } from '../../domain/panel';
import { t } from '../../i18n';
import { useGo } from '../../ui/go';
import { toast } from '../../ui/toast';
import { useWide } from '../../ui/wide';
import { useSideOpen } from '../side/open';

/** Text a new side chat starts with: the main chat's selection, shown above its composer. SideChatPane is its
 * only reader and clears it once mounted — it mounts after the page's Session does, so Session must not touch it. */
const pendingQuotes = new Map<string, string>();
export const sideChatQuote = {
  set(id: string, text: string): void { pendingQuotes.set(id, text); },
  peek(id: string): string | null { return pendingQuotes.get(id) ?? null; },
  clear(id: string): void { pendingQuotes.delete(id); },
};

/** The side chats (btw child sessions) of this session, archived ones included. */
export function useSideChats(parentId: string) {
  const query = useQuery({
    queryKey: ['sidechats', parentId],
    refetchInterval: 30000,
    queryFn: ({ signal }) => call<{ sessions: SlimSession[] }>(`/api/ext/sidechats?id=${encodeURIComponent(parentId)}`, { signal }),
    select: data => data.sessions ?? [],
  });
  return query.data ?? [];
}

/** Opens a side chat: in the side pane on a wide screen, on its own page on a phone. */
export function useOpenSideChat(parentId: string) {
  const wide = useWide(), sideOpen = useSideOpen(), go = useGo();
  return useCallback((childId: string) => {
    if (wide && sideOpen) sideOpen(parentId, { kind: 'sidechat', id: childId });
    else go.to(`/s/${encodeURIComponent(childId)}`);
  }, [parentId, wide, sideOpen, go]);
}

/** Starts a new side chat on this session and opens it. A quote becomes the side chat's first context. */
export function useStartSideChat(parentId: string) {
  const q = useQueryClient(), open = useOpenSideChat(parentId);
  return useCallback(async (quote: string) => {
    try {
      const reply = await call<{ sessionId: string }>('/api/ext/sidechat', { body: { id: parentId, openedBy: quote ? 'selection' : 'bare' }, timeoutMs: 40000 });
      if (quote) sideChatQuote.set(reply.sessionId, quote);
      // The new record can take a moment to appear in the session store; hold the cell and the page while it does.
      starting.set(reply.sessionId, Date.now() + 20000);
      void q.invalidateQueries({ queryKey: ['sidechats', parentId] });
      void q.invalidateQueries({ queryKey: ['sessions'] });
      open(reply.sessionId);
    } catch {
      toast.show({ text: t('sidechat.startFailed'), tone: 'error' });
    }
  }, [parentId, open, q]);
}
