import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent, type PointerEvent, type ReactNode, type TouchEvent, type WheelEvent } from 'react';
import type { Message } from '../../api/types';
import type { Block } from '../../domain/blocks';
import { countNewMessages, endGap, nextFollow, sameSize, showLatest, type ScrollIntent, type ScrollPosition } from '../../domain/follow';
import { local } from '../../domain/local';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useLinger } from '../../ui/linger';
import { Blocks, type LogState } from './log-blocks';

type Place = { key: string; offset: number };
type Direction = Exclude<ScrollIntent, 'scrollbar' | null>;
const measure = (b: HTMLElement): ScrollPosition => ({ top: b.scrollTop, height: b.scrollHeight, view: b.clientHeight });
const INPUT_GRACE = 180; // A wheel or key event can precede the first scroll frame.
const UP_KEYS = ['ArrowUp', 'PageUp', 'Home'];
const DOWN_KEYS = ['ArrowDown', 'PageDown', 'End'];

function readPlace(box: HTMLElement, content: HTMLElement): Place | null {
  const top = box.getBoundingClientRect().top;
  for (const el of content.querySelectorAll<HTMLElement>('[data-key]')) {
    const r = el.getBoundingClientRect();
    if (r.bottom > top + 1) return { key: el.dataset.key!, offset: r.top - top };
  }
  return null;
}

function holdPlace(box: HTMLElement, content: HTMLElement, place: Place) {
  const el = [...content.querySelectorAll<HTMLElement>('[data-key]')].find(e => e.dataset.key === place.key);
  if (!el) return;
  const moved = el.getBoundingClientRect().top - box.getBoundingClientRect().top - place.offset;
  if (moved) box.scrollTop += moved;
}

/** The scrolling run log. It stays at the end while work goes on and holds the current block while someone reads further up. */
export function Log({ id, messages, hasMore, loadingOlder, onOlder, hide, jump = 0, state, children, onWidgetPrompt, sending = false }: {
  id: string; state: LogState; jump?: number; messages: Message[]; hasMore: boolean; loadingOlder: boolean; onOlder: () => void; hide?: (b: Block) => boolean; children?: ReactNode; onWidgetPrompt?: (text: string) => void;
  /** A message is on its way: the conversation is not empty, it just has not shown it yet. */
  sending?: boolean;
}) {
  const t = useT(), box = useRef<HTMLDivElement>(null), inner = useRef<HTMLDivElement>(null);
  const mode = useRef<'follow' | 'read' | 'seek'>('follow');
  const previous = useRef<ScrollPosition | null>(null), place = useRef<Place | null>(null);
  const intent = useRef<{ direction: Direction; until: number } | null>(null);
  const finger = useRef<{ x: number; y: number } | null>(null);
  const scrollbar = useRef<number | null>(null);
  const lastMessages = useRef<readonly Message[]>([]), unread = useRef(0);
  const [latest, setLatest] = useState<number | null>(null);

  const publishLatest = useCallback((position: ScrollPosition) => {
    box.current?.toggleAttribute('data-scrolled', position.top > 1);
    if (mode.current === 'follow' || endGap(position) <= 1) unread.current = 0;
    setLatest(showLatest(mode.current !== 'read', position) ? unread.current : null);
  }, []);

  const forceEnd = useCallback(() => {
    const b = box.current!;
    mode.current = 'follow';
    place.current = null;
    intent.current = null;
    b.scrollTop = b.scrollHeight;
    previous.current = measure(b);
    publishLatest(previous.current);
  }, [publishLatest]);

  const align = useCallback(() => {
    const b = box.current!, content = inner.current!;
    const now = measure(b);
    if (mode.current === 'follow') {
      if (endGap(now) > 1) b.scrollTop = now.height;
    } else if (mode.current === 'seek') {
      if (endGap(now) <= 1) mode.current = 'follow';
      else if (previous.current && !sameSize(previous.current, now)) b.scrollTo({ top: now.height, behavior: 'smooth' });
    } else if (place.current) {
      holdPlace(b, content, place.current);
    }
    previous.current = measure(b);
    publishLatest(previous.current);
  }, [publishLatest]);

  useLayoutEffect(() => {
    lastMessages.current = [];
    finger.current = null;
    scrollbar.current = null;
    forceEnd();
    local.remove('ccdr.pos.' + id);
  }, [id, forceEnd]);

  // After changes to the transcript or the live footer, pin the end or keep the reader's block in place.
  useLayoutEffect(() => {
    if (lastMessages.current !== messages) {
      if (mode.current !== 'follow') unread.current += countNewMessages(lastMessages.current, messages);
      lastMessages.current = messages;
    }
    align();
  });
  useLayoutEffect(() => { if (jump) forceEnd(); }, [jump, forceEnd]);

  // Fonts, images, the keyboard and the dock can all reflow the log outside a React render.
  useEffect(() => {
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(align);
    observer.observe(box.current!);
    observer.observe(inner.current!, { box: 'border-box' });
    return () => observer.disconnect();
  }, [align]);

  useEffect(() => {
    const finish = (e: globalThis.PointerEvent) => {
      if (scrollbar.current === e.pointerId) scrollbar.current = null;
    };
    const clear = () => {
      scrollbar.current = null;
      intent.current = null;
    };
    window.addEventListener('pointerup', finish);
    window.addEventListener('pointercancel', finish);
    window.addEventListener('blur', clear);
    return () => {
      window.removeEventListener('pointerup', finish);
      window.removeEventListener('pointercancel', finish);
      window.removeEventListener('blur', clear);
    };
  }, []);

  const interruptSeek = () => {
    if (mode.current !== 'seek') return;
    const b = box.current!;
    b.scrollTop = b.scrollTop; // Cancel the native smooth scroll at its current offset.
    mode.current = 'read';
    previous.current = measure(b);
    place.current = readPlace(b, inner.current!);
    publishLatest(previous.current);
  };

  const startScroll = (direction: Direction) => {
    interruptSeek();
    intent.current = { direction, until: performance.now() + INPUT_GRACE };
  };

  const onWheel = (e: WheelEvent<HTMLDivElement>) => {
    if (!e.ctrlKey && !e.shiftKey && e.deltaY && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) {
      startScroll(e.deltaY < 0 ? 'up' : 'down');
    }
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || e.altKey || e.metaKey || e.ctrlKey || e.defaultPrevented) return;
    if (e.code === 'Space') startScroll(e.shiftKey ? 'up' : 'down');
    else if (UP_KEYS.includes(e.code)) startScroll('up');
    else if (DOWN_KEYS.includes(e.code)) startScroll('down');
  };
  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    const b = e.currentTarget;
    if (e.target !== b || e.pointerType === 'touch' || e.button !== 0) return;
    // Overlay scrollbars do not reserve a gutter.
    const gutter = Math.max(12, b.offsetWidth - b.clientWidth);
    if (e.clientX < b.getBoundingClientRect().right - gutter) return;
    interruptSeek();
    scrollbar.current = e.pointerId;
  };
  const trackTouch = (e: TouchEvent<HTMLDivElement>) => {
    const from = finger.current, point = e.touches.length === 1 ? e.touches[0] : undefined;
    finger.current = point ? { x: point.clientX, y: point.clientY } : null;
    if (e.type === 'touchstart') intent.current = null;
    if (e.type !== 'touchmove' || !from || !point) return;
    const dy = point.clientY - from.y;
    if (dy && Math.abs(dy) >= Math.abs(point.clientX - from.x)) startScroll(dy > 0 ? 'up' : 'down');
  };

  const onScroll = () => {
    const b = box.current!, before = previous.current, now = measure(b);
    if (!before || !sameSize(before, now) || mode.current === 'seek') {
      align();
      return;
    }
    const motion = intent.current;
    const input = scrollbar.current !== null ? 'scrollbar' : motion && motion.until >= performance.now() ? motion.direction : null;
    if (nextFollow(mode.current === 'follow', input, before, now)) {
      if (mode.current === 'read') {
        forceEnd();
        return;
      }
    } else {
      mode.current = 'read';
      place.current = readPlace(b, inner.current!);
      if (now.top < 400 && hasMore) onOlder();
    }
    if (motion && input === 'down' && now.top > before.top) motion.until = performance.now() + INPUT_GRACE;
    previous.current = now;
    publishLatest(now);
  };

  const returnToEnd = (e: MouseEvent<HTMLButtonElement>) => {
    const b = box.current!;
    if (e.detail === 0) b.focus({ preventScroll: true });
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
      forceEnd();
      return;
    }
    mode.current = 'seek';
    intent.current = null;
    place.current = null;
    setLatest(null);
    b.scrollTo({ top: b.scrollHeight, behavior: 'smooth' });
  };

  const [shownLatest, jumpLeaving] = useLinger(latest, 160);
  const count = shownLatest ? t('log.newMessages', { n: shownLatest }) : null;
  return (
    <div className="logwrap">
      <div className="sc" ref={box} onScroll={onScroll} onScrollEnd={() => { intent.current = null; }}
        onWheel={onWheel} onKeyDown={onKeyDown} onPointerDown={onPointerDown}
        onTouchStart={trackTouch} onTouchMove={trackTouch} onTouchEnd={trackTouch} onTouchCancel={() => { finger.current = null; }}
        style={{ overflowAnchor: 'none' }} tabIndex={0}>
        <div className="log" ref={inner} data-session={id}>
          {loadingOlder && <div className="nt" role="status">{t('log.older')}</div>}
          {messages.length ? <Blocks id={id} messages={messages} hide={hide} state={state} onWidgetPrompt={onWidgetPrompt} /> : !sending && <div className="empty">{t('log.empty')}</div>}
          {children}
        </div>
      </div>
      {shownLatest !== null && <button type="button" className={['jump', count && 'counted', jumpLeaving && 'bye'].filter(Boolean).join(' ')} inert={jumpLeaving || undefined}
        aria-label={count ? t('log.latestWithCount', { count }) : t('log.latest')} onClick={returnToEnd}>
        <Icon name="dw" small />{count}
      </button>}
    </div>
  );
}
