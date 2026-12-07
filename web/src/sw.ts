import { answer, kindOf, notificationFor, openTarget, STORE, takeIn, type Lang } from './sw-core';

const sw = self as unknown as ServiceWorkerGlobalScope;
sw.addEventListener('install', e => {
  void sw.skipWaiting();
  e.waitUntil((async () => { const c = await caches.open(STORE), files = await takeIn(await fetch('/', { credentials: 'same-origin' }), c); if (files.length) await Promise.all([...files, '/boot.js'].map(async f => { const r = await fetch(f); if (r.ok) await c.put(f, r); })); })().catch(() => {}));
});
sw.addEventListener('fetch', e => { const k = kindOf(e.request, location.origin); if (k) e.respondWith(caches.open(STORE).then(c => answer(e.request, k, () => fetch(e.request), c))); });
sw.addEventListener('activate', e => e.waitUntil(sw.clients.claim()));

async function lang(): Promise<Lang> {
  try { const r = await (await caches.open('ccdr-lang')).match('/lang'); if ((await r?.text()) === 'zh-CN') return 'zh-CN'; } catch { /* not chosen yet */ }
  return 'en';
}
sw.addEventListener('push', e => e.waitUntil((async () => {
  let p = null; try { p = e.data?.json(); } catch { /* shown as "something new" */ }
  const n = notificationFor(p, await lang());
  await sw.registration.showNotification(n.title, n.options);
})()));
sw.addEventListener('notificationclick', e => { e.notification.close(); e.waitUntil(openTarget(e.notification.data ?? {}, sw.clients)); });
