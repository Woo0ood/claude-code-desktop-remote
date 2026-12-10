import { useEffect, useRef, useState } from 'react';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { toast } from '../../ui/toast';

function replyText(button: HTMLButtonElement) {
  // The log already rendered Markdown with the app's link and HTML rules.
  // The reply's action row sits in the entry that ends the reply; its text is there or in an entry before it.
  let entry = button.closest('[data-key]');
  while (entry && !entry.matches('[data-key]:has(> .tx)')) entry = entry.previousElementSibling;
  const reply = entry?.querySelector(':scope > .tx')?.cloneNode(true) as HTMLElement | undefined;
  if (!reply) return '';
  reply.querySelectorAll('pre').forEach(code => code.remove());
  reply.querySelectorAll('p, li, br, tr, th, td, h1, h2, h3, h4, h5, h6').forEach(block => block.after(' '));
  return reply.textContent?.replace(/\s+/g, ' ').trim() ?? '';
}

/** The language a reply is written in: Chinese when it has Han characters, English when it is Latin script. */
function textLanguage(text: string): string {
  if (/\p{Script=Han}/u.test(text) && !/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(text)) return 'zh-CN';
  if (/[A-Za-z]/.test(text) && !/[^\p{Script=Latin}\p{Script=Common}\p{Script=Inherited}]/u.test(text)) return 'en-US';
  return language();
}

const CHUNK = 200;
/** Sentences joined up to about CHUNK characters. Long utterances stop early in some browsers. */
export function chunks(text: string): string[] {
  const sentences = text.match(/[^。！？!?；;.]+[。！？!?；;.]*\s*|.+/gu) ?? [text];
  const out: string[] = [];
  let part = '';
  for (const sentence of sentences) {
    for (let piece = sentence; piece; ) {
      const room = CHUNK - part.length;
      if (piece.length <= room) { part += piece; piece = ''; continue; }
      if (part) { out.push(part.trim()); part = ''; continue; }
      // One sentence longer than a chunk: break it after a comma or a space near the limit.
      const cut = Math.max(piece.lastIndexOf('，', CHUNK), piece.lastIndexOf(',', CHUNK), piece.lastIndexOf(' ', CHUNK));
      const at = cut > CHUNK / 2 ? cut + 1 : CHUNK;
      out.push(piece.slice(0, at).trim());
      piece = piece.slice(at);
    }
  }
  if (part.trim()) out.push(part.trim());
  return out.filter(Boolean);
}

let silence: HTMLAudioElement | null = null;
/** iOS mutes speech with the ring/silent switch. Media playback is not muted, so a silent loop plays while it reads. */
function holdAudio(on: boolean) {
  const session = (navigator as Navigator & { audioSession?: { type: string } }).audioSession;
  try { if (session) session.type = on ? 'playback' : 'auto'; } catch { /* older Safari */ }
  if (!on) { silence?.pause(); return; }
  if (!silence) {
    // Half a second of 8 kHz, 8-bit mono silence as a WAV file.
    const samples = 4000, bytes = new Uint8Array(44 + samples).fill(128), view = new DataView(bytes.buffer);
    const text = (at: number, s: string) => [...s].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)));
    text(0, 'RIFF'); view.setUint32(4, 36 + samples, true); text(8, 'WAVEfmt '); view.setUint32(16, 16, true);
    view.setUint16(20, 1, true); view.setUint16(22, 1, true); view.setUint32(24, 8000, true); view.setUint32(28, 8000, true);
    view.setUint16(32, 1, true); view.setUint16(34, 8, true); text(36, 'data'); view.setUint32(40, samples, true);
    silence = new Audio(URL.createObjectURL(new Blob([bytes], { type: 'audio/wav' })));
    silence.loop = true;
    silence.setAttribute('playsinline', '');
  }
  void silence.play().catch(() => { /* speech may still be audible */ });
}

export function ReadAloud({ reply }: { reply: string }) {
  const t = useT(), speech = window.speechSynthesis;
  // Kept so the browser does not drop them before their events arrive.
  const current = useRef<SpeechSynthesisUtterance[] | null>(null);
  const [speaking, setSpeaking] = useState(false);
  useEffect(() => {
    return () => {
      if (current.current) {
        current.current = null;
        speech?.cancel();
        holdAudio(false);
      }
    };
  }, [reply, speech]);
  useEffect(() => setSpeaking(false), [reply]);
  if (!speech || typeof window.SpeechSynthesisUtterance !== 'function') return null;

  function stop() {
    current.current = null;
    speech.cancel();
    holdAudio(false);
    setSpeaking(false);
  }

  function toggle(button: HTMLButtonElement) {
    if (current.current) { stop(); return; }
    const text = replyText(button);
    if (!text) {
      toast.show({ text: t('readAloud.empty') });
      return;
    }
    // A reading cut off earlier, by a reload or a hidden tab, can leave the queue stuck.
    if (speech.speaking || speech.pending) speech.cancel();
    speech.resume();
    holdAudio(true);

    const lang = textLanguage(text);
    const parts = chunks(text).map(part => {
      const utterance = new SpeechSynthesisUtterance(part);
      utterance.lang = lang; // The browser picks its default voice for the language.
      return utterance;
    });
    const mine = parts;
    const done = (failed: boolean) => {
      if (current.current !== mine) return;
      current.current = null;
      holdAudio(false);
      setSpeaking(false);
      if (failed) toast.show({ text: t('readAloud.failed'), tone: 'error' });
    };
    parts.at(-1)!.onend = () => done(false);
    for (const part of parts) {
      part.onerror = event => { if (event.error !== 'interrupted' && event.error !== 'canceled') done(true); };
    }
    current.current = mine;
    setSpeaking(true);
    try {
      for (const part of parts) speech.speak(part);
    } catch {
      done(true);
    }
  }
  return <IconButton icon={speaking ? 'mute' : 'vol'} on={speaking} label={t(speaking ? 'readAloud.stop' : 'readAloud.start')} onClick={e => toggle(e.currentTarget)} />;
}
