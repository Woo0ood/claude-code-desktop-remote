import { call } from '../api/http';
import { local } from './local';

/** Once per new set of numbers: what this phone says about its screen, into the computer's own log. Sizes only. */
export function reportSizes(): void {
  const probe = document.createElement('div'); probe.style.cssText = 'position:fixed;visibility:hidden;height:100vh;padding:env(safe-area-inset-top) 0 env(safe-area-inset-bottom);box-sizing:border-box'; document.body.append(probe);
  const s = getComputedStyle(probe), end = (q: string) => Math.round(document.querySelector(q)?.getBoundingClientRect().bottom ?? -1);
  const msg = `sizes screen=${screen.width}x${screen.height} inner=${innerWidth}x${innerHeight} visual=${Math.round(visualViewport?.height ?? 0)}+${Math.round(visualViewport?.offsetTop ?? 0)} vh100=${probe.offsetHeight} top=${parseInt(s.paddingTop)} bottom=${parseInt(s.paddingBottom)} app=${end('#app')} dock=${end('.dk')} box=${end('form.in')} list=${end('.nw')}`;
  probe.remove();
  if (local.get('ccdr.sizes', '') === msg) return;
  local.set('ccdr.sizes', msg); void call('/api/clientlog', { body: { msg, ua: navigator.userAgent } }).catch(() => {});
}
