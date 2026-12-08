import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { setImmediate } from 'node:timers/promises';

// Load the web sources with Node's test runner, including Vite-style relative imports.
const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('.ts') && specifier.startsWith('.')) {
      for (const suffix of ['.ts', '/index.ts']) {
        if (existsSync(new URL(specifier + suffix, context.parentURL))) return next(specifier + suffix, context);
      }
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url.startsWith(new URL('../src/', import.meta.url).href)) {
      const source = readFileSync(new URL(url), 'utf8');
      return { format: 'module', shortCircuit: true, source: url.endsWith('.json')
        ? `export default ${JSON.stringify(JSON.parse(source))}`
        : stripTypeScriptTypes(source, { mode: 'transform' }) };
    }
    return next(url, context);
  },
});
const { createOutbox } = await import('../src/domain/outbox.ts');
const { pendingView, pendingTexts } = await import('../src/domain/pending.ts');
hooks.deregister();

// A sent message is on screen exactly once from the moment it is sent: in the pending list until the conversation
// shows it, then in the conversation. These cover the hand-offs that used to blink, move or show it twice.
const T = s => new Date(Date.parse('2026-12-08T10:00:00Z') + s * 1000).toISOString();
const user = (s, text, extra = {}) => ({ role: 'user', ts: T(s), text, ...extra });
const base = [user(0, 'earlier'), { role: 'assistant', ts: T(1), text: 'ok' }];
const out = o => ({ cmid: 'c1', sid: 's', text: 'fix the bug', atts: [], at: Date.parse(T(2)), tries: 1, next: 0, error: '', state: 'accepted', after: T(1), jobId: 'j1', ...o });
const pc = o => ({ id: 'ob_j1', session: 's', text: 'fix the bug', at: Date.parse(T(2)), state: 'pending', held: false, accepted: false, notDelivered: false, ...o });

test('a delivered message stays pending until the conversation shows it, then leaves in the same render', () => {
  assert.equal(pendingView([out({ state: 'delivered' })], [pc()], base).length, 1);
  const shown = [...base, user(3, 'fix the bug')];
  assert.equal(pendingView([out({ state: 'delivered' })], [pc()], shown).length, 0);
  assert.equal(pendingView([out()], [pc()], shown).length, 0, 'shown before its result came: still once');
});

test("the computer's copy of a message merges with this device's and hides once shown", () => {
  assert.equal(pendingView([out()], [pc()], base).length, 1);
  assert.equal(pendingView([], [pc()], base).length, 1, 'sent from another device');
  assert.equal(pendingView([], [pc()], [...base, user(3, 'fix the bug')]).length, 0);
});

test('a message held while Claude is busy stays pending, and its queued row in the conversation is hidden by text', () => {
  const view = pendingView([out({ state: 'delivered', held: true })], [pc({ held: true })], [...base, user(3, 'fix the bug', { queued: true })]);
  assert.equal(view.length, 1);
  assert.ok(pendingTexts(view).has('fix the bug'));
});

test('the same words sent twice need two rows, and an older identical row does not count', () => {
  const a = out({ cmid: 'a', jobId: 'ja', state: 'delivered' }), b = out({ cmid: 'b', jobId: 'jb', state: 'delivered', at: Date.parse(T(2.5)) });
  assert.deepEqual(pendingView([a, b], [], [...base, user(3, 'fix the bug')]).map(e => e.key), ['b']);
  assert.equal(pendingView([out({ text: 'earlier', state: 'delivered' })], [], base).length, 1);
  assert.equal(pendingView([out({ state: 'new', after: undefined })], [], [...base, user(3, 'fix the bug')]).length, 1, 'not sent yet');
});

test('files are matched before the words, as Claude receives them', () => {
  const o = out({ atts: ['/u/a.png'], state: 'delivered' });
  assert.equal(pendingView([o], [], [...base, user(3, '@/u/a.png\nfix the bug')]).length, 0);
  assert.equal(pendingView([o], [], [...base, user(3, 'fix the bug')]).length, 1);
});

test('a delivered message does not hold back the next one, and a new session shows its first prompt', async t => {
  let stored = '[]';
  const posts = [];
  const box = createOutbox({
    storage: { read: () => stored, write: v => { stored = v; }, onChange: () => () => {} },
    post: async item => { posts.push(item.text); return { jobId: 'job' + posts.length }; },
    status: async () => ({ known: false }), lock: async work => { await work(); return true; },
  });
  t.after(() => box.dispose());
  box.seen('s', base);
  const first = box.add('s', 'fix the bug');
  await setImmediate();
  box.onResult({ jobId: 'job1', id: 's', ok: true, cmid: first.cmid, error: null, delivery: 'generating', confirmed: false, outboxId: 'ob_job1' });
  assert.equal(box.list('s')[0].state, 'delivered');
  box.add('s', 'second');
  await setImmediate();
  assert.deepEqual(posts, ['fix the bug', 'second']);
  box.seen('s', [...base, user(3, 'fix the bug')]);
  assert.deepEqual(box.list('s').map(i => i.text), ['second']);

  box.addDelivered('new', 'start the project');
  assert.equal(pendingView(box.list('new'), [], []).length, 1);
  box.seen('new', [{ role: 'user', ts: new Date().toISOString(), text: 'start the project' }]);
  assert.deepEqual(box.list('new'), []);
});
