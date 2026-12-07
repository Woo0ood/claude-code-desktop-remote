import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type Ref, type RefObject } from 'react';
import type { SlimSession } from '../../api/types';
import { outbox } from '../../api/outgoing';
import { drafts } from '../../domain/drafts';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { useWide } from '../../ui/wide';
import { AttachmentChips } from '../attach/attachments';
import { isPicture } from '../attach/upload';
import { useAttachments } from '../attach/use-attachments';
import { useCommandPicker } from '../commands/command-picker';
import type { useStop } from '../controls/stop';
import { useCell } from '../split/cell';
import { ComposerRow } from './composer-row';

/** Where the browser sizes a text box by its content, nothing has to be measured. */
const OWN = typeof CSS !== 'undefined' && !!CSS.supports?.('field-sizing: content');
const quoted = (s: string) => s.trim().split('\n').slice(0, 12).map(l => '> ' + l).join('\n');

export function useComposerBox(box: RefObject<HTMLTextAreaElement | null>, measure: RefObject<HTMLTextAreaElement | null>, text: string, focused: boolean, enabled = true) {
  const wide = useWide();
  // Measured on a hidden twin: folding the real one up to measure it moves the whole log at every letter.
  useLayoutEffect(() => { const b = box.current, m = measure.current; if (!b || !m) return; m.style.width = b.clientWidth + 'px'; m.value = text; const h = Math.min(Math.max(m.scrollHeight, 40), 150) + 'px'; if (b.style.height !== h) b.style.height = h; }, [text, wide]);
  const autoFocus = useEffectEvent((options?: FocusOptions) => { if (focused && enabled) box.current?.focus(options); });
  useEffect(() => { if (wide && !document.querySelector('[role=dialog]')) autoFocus({ preventScroll: true }); }, [wide, enabled]);
  return autoFocus;
}

export function ComposerMeasure({ measure }: { measure: RefObject<HTMLTextAreaElement | null> }) {
  return OWN ? null : <textarea ref={measure} className="ms" aria-hidden="true" tabIndex={-1} readOnly rows={1} />;
}

export function Composer({ id, session, running, stop, quote, onQuoteDone, onSent, tools, inputRef, suggestion, onContentChange }: {
  id: string; session: SlimSession | null; running: boolean; stop: ReturnType<typeof useStop>; quote: string | null;
  onQuoteDone: () => void; onSent: () => void; tools?: ReactNode; inputRef: Ref<HTMLTextAreaElement>;
  suggestion?: string | null; onContentChange?: (hasContent: boolean) => void;
}) {
  const t = useT(), wide = useWide(), [text, setText] = useState(() => drafts.get(id)), box = useRef<HTMLTextAreaElement | null>(null), measure = useRef<HTMLTextAreaElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const cell = useCell(), focused = cell?.focused ?? true;
  const attach = useAttachments(id), { add } = attach;
  const hasContent = !!text.trim() || !!attach.files.length;
  useLayoutEffect(() => { onContentChange?.(hasContent); }, [hasContent, onContentChange]);
  const change = (v: string) => { setText(v); drafts.set(id, v); };
  const commands = useCommandPicker(id, text, v => {
    change(v);
    box.current?.focus({ preventScroll: true });
  });
  useLayoutEffect(() => drafts.subscribe(id, setText), [id]);
  const autoFocus = useComposerBox(box, measure, text, focused);
  useEffect(() => { if (quote) autoFocus(); }, [quote]);
  useEffect(() => {
    const dock = box.current?.closest<HTMLElement>('.dk');
    if (!dock) return;
    const over = (e: DragEvent) => {
      if (!e.dataTransfer?.types.includes('Files')) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = attach.busy ? 'none' : 'copy';
    };
    const drop = (e: DragEvent) => {
      if (!e.dataTransfer?.files.length) return;
      e.preventDefault();
      add(Array.from(e.dataTransfer.files));
    };
    dock.addEventListener('dragover', over);
    dock.addEventListener('drop', drop);
    return () => {
      dock.removeEventListener('dragover', over);
      dock.removeEventListener('drop', drop);
    };
  }, [add, attach.busy]);

  const send = () => {
    const say = text.trim();
    if (!say && !attach.files.length) return box.current?.focus();
    const message = quote ? [quoted(quote), say].filter(Boolean).join('\n\n') : say;
    void attach.send(paths => {
      // Stored by the outbox before the box is emptied.
      outbox.add(id, message, paths);
      drafts.clear(id); onQuoteDone(); onSent();
    });
  };
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;   // Enter that picks a word
    // Claude's suggested next step shows in the empty box; the right arrow puts it in, as in Claude itself.
    if (e.key === 'ArrowRight' && suggestion && !text && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) { e.preventDefault(); change(suggestion); return; }
    if (commands.onKey(e)) { e.preventDefault(); e.stopPropagation(); return; }
    const cmd = e.metaKey || e.ctrlKey;
    if (e.key === 'Enter' && (cmd || (wide && !e.shiftKey))) {
      e.preventDefault();
      e.stopPropagation();
      if (!cmd || focused) send();
    }
  };
  return (
    <form className="in" ref={form} onSubmit={e => { e.preventDefault(); send(); }}>
      {quote && <div className="qt"><span className="one grow">{quote}</span><IconButton icon="x" label={t('quote.remove')} disabled={attach.busy} onClick={onQuoteDone} /></div>}
      <AttachmentChips {...attach} />
      {commands.list}
      <textarea {...commands.inputProps} ref={el => { box.current = el; if (typeof inputRef === 'function') inputRef(el); else if (inputRef) inputRef.current = el; }} rows={1} value={text} onChange={e => { commands.reset(); change(e.target.value); }} onKeyDown={onKey}
        onPaste={e => {
          const images = Array.from(e.clipboardData.files).filter(isPicture);
          if (images.length) { e.preventDefault(); add(images); }
        }} readOnly={attach.busy} aria-label={t('compose.label')} placeholder={running ? t('compose.running') : suggestion ? `${suggestion}  →` : t('compose.idle')} enterKeyHint={wide ? 'send' : 'enter'} />
      <ComposerMeasure measure={measure} />
      <ComposerRow form={form} id={id} session={session} attach={attach} tools={tools}
        stop={running ? stop : undefined} showStop={running && !hasContent}
        canSend={!attach.busy && (attach.files.length ? attach.online : !!text.trim())} />
    </form>
  );
}
