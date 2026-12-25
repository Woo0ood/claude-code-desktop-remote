import { call } from '../api/http';
import { local } from './local';

/** Once per new set of numbers: what this phone says about its screen, into the computer's own log. Sizes only. */
export function reportSizes(): void {
  const probe = document.createElement('div'); probe.style.cssText = 'position:fixed;visibility:hidden;height:100vh;padding:env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);box-sizing:border-box'; document.body.append(probe);
  const s = getComputedStyle(probe), end = (q: string) => Math.round(document.querySelector(q)?.getBoundingClientRect().bottom ?? -1);
  const msg = `sizes screen=${screen.width}x${screen.height} inner=${innerWidth}x${innerHeight} visual=${Math.round(visualViewport?.height ?? 0)}+${Math.round(visualViewport?.offsetTop ?? 0)} vh100=${probe.offsetHeight} top=${parseInt(s.paddingTop)} right=${parseInt(s.paddingRight)} bottom=${parseInt(s.paddingBottom)} left=${parseInt(s.paddingLeft)} app=${end('#app')} dock=${end('.dk')} box=${end('form.in')} list=${end('.nw')}`;
  probe.remove();
  if (local.get('ccdr.sizes', '') === msg) return;
  local.set('ccdr.sizes', msg); void call('/api/clientlog', { body: { msg, ua: navigator.userAgent } }).catch(() => {});
}

type Seen = { inner: number; height: number; scale: number; offsetTop: number; scrollY: number; origin: number; typing: boolean };
type Chosen = { height: number; top: number; keys: boolean };

/** The last few things the phone said about its visible part, and where the app went, so an odd height in the log comes
 *  with the steps that led to it. Sizes and event names only; sent at most once a minute and a few times per opening. */
export function viewportTrail() {
  const steps: string[] = [], born = Date.now(); let last = '', sent = 0, at = 0;
  const push = (step: string, key: string) => { if (key === last) return; last = key; steps.push(step); if (steps.length > 7) steps.shift(); };
  const when = () => `${Math.round((Date.now() - born) / 100) / 10}s`;
  return {
    mark(why: string) { push(`${why}@${when()}`, why + Date.now()); },
    note(why: string, s: Seen, box: Chosen) {
      const n = `i${Math.round(s.inner)} v${Math.round(s.height)}+${Math.round(s.offsetTop)} z${s.scale.toFixed(2)} y${Math.round(s.scrollY)} o${Math.round(s.origin)}${s.typing ? 'f' : ''}>${box.height}@${box.top}${box.keys ? 'k' : ''}`;
      push(`${why}@${when()} ${n}`, n);
    },
    send(kind: string) {
      if (sent >= 5 || Date.now() - at < 60_000) return;
      sent++; at = Date.now();
      const end = (q: string) => { const r = document.querySelector(q)?.getBoundingClientRect(); return r ? `${Math.round(r.top)}-${Math.round(r.bottom)}` : '-'; };
      const msg = `viewport ${kind} screen=${screen.width}x${screen.height} app=${end('#app')} dock=${end('.dk')} | ${steps.join(' | ')}`;
      void call('/api/clientlog', { body: { msg, ua: navigator.userAgent } }).catch(() => {});
    },
  };
}
