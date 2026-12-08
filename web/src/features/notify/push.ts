import { create } from 'zustand';
import { asFailure } from '../../api/errors';
import { call } from '../../api/http';
import { installed, iPhone } from '../../domain/install';
import { local } from '../../domain/local';

const OFF = 'ccdr.push.off';
type Unavailable = 'insecure' | 'install' | 'unsupported' | 'denied';
type PushError = 'permission' | 'worker' | 'key' | 'subscribe' | 'unsubscribe' | 'storage' | 'account';

export function unavailable(): Unavailable | undefined {
  if (!window.isSecureContext) return 'insecure';
  if (iPhone() && !installed()) return 'install';
  if (!navigator.serviceWorker || typeof PushManager === 'undefined' || typeof Notification === 'undefined') return 'unsupported';
  if (Notification.permission === 'denied') return 'denied';
}

let worker: Promise<ServiceWorkerRegistration> | undefined;
export function registerWorker(): Promise<ServiceWorkerRegistration> {
  return worker ??= navigator.serviceWorker.register('/sw.js').catch(error => {
    worker = undefined;
    throw error;
  });
}

async function activeWorker(): Promise<ServiceWorkerRegistration> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      registerWorker().then(() => navigator.serviceWorker.ready),
      new Promise<never>((_, reject) => { timer = setTimeout(() => reject(new Error('sw-ready-timeout')), 10000); }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

export const pushState = create<{ on: boolean; busy: boolean; error?: PushError }>(() => ({ on: false, busy: false }));

async function report(ok: boolean, reason = '', detail = '') {
  await call('/api/push/state', { body: {
    ok, reason, detail, permission: globalThis.Notification?.permission ?? '', secure: !!window.isSecureContext,
  } }).catch(() => {});
}

function keyBytes(key: string) {
  const base64 = key.replace(/-/g, '+').replace(/_/g, '/');
  return Uint8Array.from(atob(base64), c => c.charCodeAt(0));
}

function principal() {
  try { return localStorage.getItem('baton.principal') ?? ''; } catch { return ''; }
}

function withPushLock(work: () => Promise<void>) {
  return navigator.locks ? navigator.locks.request(OFF, work) : work();
}

async function subscribe(key: string | undefined, quiet: boolean) {
  let stage: PushError = 'permission';
  try {
    const permission = quiet || Notification.permission === 'granted' ? Notification.permission : await Notification.requestPermission();
    if (permission !== 'granted') {
      pushState.setState({ on: false, error: quiet || permission === 'denied' ? undefined : 'permission' });
      return void report(false, permission === 'denied' ? 'denied' : 'not-granted');
    }
    stage = 'key';
    if (!key) throw new Error('no-vapid-key');
    const applicationServerKey = keyBytes(key);
    stage = 'worker';
    await withPushLock(async () => {
      if (quiet && local.get(OFF, false)) return void report(false, 'turned-off');
      const reg = await activeWorker();
      stage = 'subscribe';
      let sub = await reg.pushManager.getSubscription();
      if (sub) {
        const oldKey = new Uint8Array(sub.options?.applicationServerKey ?? new ArrayBuffer(0));
        if (oldKey.length !== applicationServerKey.length || !oldKey.every((v, i) => v === applicationServerKey[i])) {
          if (!await sub.unsubscribe() && await reg.pushManager.getSubscription()) throw new Error('unsubscribe-failed');
          sub = null;
        }
      }
      sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey });
      await call('/api/push/subscribe', { body: { ...sub.toJSON(), as: principal() } });
      local.remove(OFF);
      pushState.setState({ on: true });
      void report(true);
    });
  } catch (error) {
    const failure = asFailure(error);
    pushState.setState({ on: false, error: failure.code === 'NOT_AVAILABLE' ? 'account' : stage });
    void report(false, stage === 'worker' ? 'sw-failed' : stage === 'key' ? 'no-vapid-key' : 'error', failure.code ?? stage);
  }
}

export async function updatePush(action: 'open' | 'on' | 'off', key?: string) {
  if (pushState.getState().busy) return;
  const reason = unavailable();
  if (reason) return void report(false, reason);
  if (action === 'open' && local.get(OFF, false)) return void report(false, 'turned-off');

  pushState.setState({ busy: true, error: undefined });
  try {
    if (action !== 'off') return await subscribe(key, action === 'open');

    try {
      await withPushLock(async () => {
        // Permission stays granted after unsubscribe. Save the user's choice so the next open
        // cannot mistake it for a subscription the browser dropped.
        if (!local.set(OFF, true)) {
          pushState.setState({ error: 'storage' });
          return;
        }
        try {
          const reg = await activeWorker();
          const sub = await reg.pushManager.getSubscription();
          if (sub && !await sub.unsubscribe() && await reg.pushManager.getSubscription()) throw new Error('unsubscribe-failed');
        } catch (error) {
          local.remove(OFF);
          throw error;
        }
        pushState.setState({ on: false });
        void report(false, 'turned-off');
      });
    } catch {
      pushState.setState({ error: 'unsubscribe' });
    }
  } finally {
    pushState.setState({ busy: false });
  }
}

/** As Claude Desktop does when you go to a session: its turn-end and question notices go, and its approval
 * notice once nothing waits for approval. */
export function closeSessionNotices(id: string, approvalOpen: boolean) {
  if (!navigator.serviceWorker) return;
  const tags = [`sess-${id}`, `question-${id}`, ...approvalOpen ? [] : [`approval-${id}`]];
  void navigator.serviceWorker.getRegistration()
    .then(reg => Promise.all(tags.map(tag => reg?.getNotifications({ tag }))))
    .then(lists => lists.flat().forEach(n => n?.close()))
    .catch(() => {});
}
