import { useEffect, useRef, useState } from 'react';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { toast } from '../../ui/toast';
import './read-aloud.css';

function replyText(button: HTMLButtonElement) {
  // The log already rendered Markdown with the app's link and HTML rules.
  let entry = button.parentElement?.previousElementSibling;
  while (entry && !entry.matches('[data-key]:has(> .tx)')) entry = entry.previousElementSibling;
  const reply = entry?.firstElementChild?.cloneNode(true) as HTMLElement | undefined;
  if (!reply) return '';
  reply.querySelectorAll('pre').forEach(code => code.remove());
  reply.querySelectorAll('p, li, br, tr, th, td, h1, h2, h3, h4, h5, h6').forEach(block => block.after(' '));
  return reply.textContent?.replace(/\s+/g, ' ').trim() ?? '';
}

export function ReadAloud({ reply }: { reply: string }) {
  const t = useT(), speech = window.speechSynthesis;
  const current = useRef<SpeechSynthesisUtterance | null>(null);
  const [speaking, setSpeaking] = useState(false);
  useEffect(() => {
    return () => {
      if (current.current) {
        current.current = null;
        speech?.cancel();
      }
    };
  }, [reply, speech]);
  useEffect(() => setSpeaking(false), [reply]);
  if (!speech || typeof window.SpeechSynthesisUtterance !== 'function') return null;

  function toggle(button: HTMLButtonElement) {
    if (current.current) {
      current.current = null;
      speech.cancel();
      setSpeaking(false);
      return;
    }
    const text = replyText(button);
    if (!text) {
      toast.show({ text: t('readAloud.empty') });
      return;
    }
    const utterance = new SpeechSynthesisUtterance(text);
    const chinese = /\p{Script=Han}/u.test(text) && !/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(text);
    const lang = chinese ? 'zh-CN' : language();
    const voices = speech.getVoices().filter(voice => voice.lang.split('-')[0]?.toLowerCase() === lang.split('-')[0]);
    utterance.lang = lang;
    utterance.voice = voices.find(voice => voice.localService && voice.lang === lang)
      ?? voices.find(voice => voice.localService) ?? voices.find(voice => voice.lang === lang) ?? voices[0] ?? null;
    const done = (failed: boolean) => {
      if (current.current !== utterance) return;
      current.current = null;
      setSpeaking(false);
      if (failed) toast.show({ text: t('readAloud.failed'), tone: 'error' });
    };
    utterance.onend = () => done(false);
    utterance.onerror = () => done(true);
    current.current = utterance;
    setSpeaking(true);
    try {
      speech.speak(utterance);
    } catch {
      done(true);
    }
  }
  return <button className="read-aloud" type="button" onClick={e => toggle(e.currentTarget)}>{t(speaking ? 'readAloud.stop' : 'readAloud.start')}</button>;
}
