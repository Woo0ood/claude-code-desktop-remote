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
const { createOutbox, needsManualRetry } = await import('../src/domain/outbox.ts');
const { ApiError, readFailure } = await import('../src/api/errors.ts');
const { t: translate } = await import('../src/i18n/index.ts');
hooks.deregister();

function fixture(t, post, status, initial = []) {
  let stored = JSON.stringify(initial);
  const outbox = createOutbox({
    storage: { read: () => stored, write: value => { stored = value; }, onChange: () => () => {} },
    post, status,
    lock: async work => { await work(); return true; },
  });
  t.after(() => outbox.dispose());
  return outbox;
}

test('permanent refusal waits for manual retry and keeps the same message bubble', async t => {
  const posts = [];
  const failure = { jobId: 'old-job', ok: false, error: 'SESSION_ACTIVE_ELSEWHERE' };
  const outbox = fixture(t, async item => {
    posts.push(item);
    if (posts.length === 1) {
      throw new ApiError(readFailure(503, { failed: true, error: failure.error, jobId: failure.jobId }));
    }
    outbox.onResult({ ...failure, cmid: item.cmid });
    return { jobId: 'new-job' };
  }, async () => ({ known: true, done: true, result: failure }));

  const original = outbox.add('session', 'try this', ['/file']);
  await setImmediate();
  assert.equal(outbox.list()[0].error, 'SESSION_ACTIVE_ELSEWHERE');
  assert.equal(needsManualRetry(outbox.list()[0]), true);
  assert.match(translate('error.SESSION_ACTIVE_ELSEWHERE'), /Close it there, then try again/);
  outbox.wake();
  await setImmediate();
  assert.equal(posts.length, 1);

  outbox.retry(original.cmid);
  await setImmediate();
  assert.equal(posts.length, 2);
  assert.equal(posts[1].cmid, original.cmid);
  assert.equal(posts[1].retryJobId, failure.jobId);
  assert.equal(posts[1].text, original.text);
  assert.deepEqual(posts[1].atts, original.atts);
  assert.equal(outbox.list()[0].state, 'accepted');
  outbox.onResult({ ...failure, cmid: original.cmid });
  assert.equal(outbox.list()[0].jobId, 'new-job');
  outbox.onResult({ jobId: 'new-job', cmid: original.cmid, ok: true });
  // Delivered, it stays on screen as the same bubble until the conversation shows it.
  assert.equal(outbox.list()[0].state, 'delivered');
  assert.equal(outbox.list()[0].cmid, original.cmid);
  assert.equal(outbox.list()[0].error, '');
  outbox.seen('session', [{ role: 'user', ts: new Date().toISOString(), text: '@/file\ntry this' }]);
  assert.deepEqual(outbox.list(), []);
});

test('a queued message the computer takes back leaves the phone as soon as it is cancelled', async t => {
  const outbox = fixture(t, async () => ({ jobId: 'job-1' }), async () => ({ known: true, running: true }));
  const item = outbox.add('session', '/compact');
  await setImmediate();
  outbox.onResult({ jobId: 'job-1', cmid: item.cmid, ok: true, held: true });
  assert.equal(outbox.list()[0].held, true);
  outbox.cancelled('ob_other-job');
  assert.equal(outbox.list().length, 1);
  outbox.cancelled('ob_job-1');
  assert.deepEqual(outbox.list(), []);
});

test('a legacy BAD_CWD item retries only on request and reuses the failed job ID after a lost reply', async t => {
  const posts = [];
  const saved = { cmid: 'legacy', sid: 'session', text: 'try this', at: Date.now(), tries: 1, state: 'waiting', next: 0, error: 'BAD_CWD' };
  const outbox = fixture(t, async item => {
    posts.push(item);
    if (posts.length === 1) throw new ApiError({ kind: 'offline', code: null, detail: null });
    return { jobId: 'replacement', again: true };
  }, async () => posts.length < 2
    ? { known: true, done: true, result: { jobId: 'failed-job', ok: false, error: 'BAD_CWD' } }
    : { known: true, running: true }, [saved]);

  outbox.wake();
  await setImmediate();
  assert.equal(needsManualRetry(outbox.list()[0]), true);
  assert.equal(posts.length, 0);
  outbox.retry(saved.cmid);
  await setImmediate();
  assert.equal(outbox.list()[0].state, 'waiting');
  outbox.wake();
  await setImmediate();
  assert.deepEqual(posts.map(post => post.retryJobId), ['failed-job', 'failed-job']);
  assert.equal(outbox.list()[0].jobId, 'replacement');
});
