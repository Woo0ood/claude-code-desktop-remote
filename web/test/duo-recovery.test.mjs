import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/ui/duo-recovery.ts', import.meta.url), 'utf8'));
const { duoRecovery } = await import(`data:text/javascript,${encodeURIComponent(source)}`);
const original = 'width=device-width,initial-scale=1,viewport-fit=cover';

function phone(t) {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const meta = { content: original }, view = { width: 951, height: 669 }, actions = [];
  const listeners = new Map();
  globalThis.window = {
    innerWidth: 951, innerHeight: 669,
    addEventListener(name, fn) { listeners.set(name, fn); },
    removeEventListener(name, fn) { if (listeners.get(name) === fn) listeners.delete(name); },
  };
  globalThis.document = {
    documentElement: { clientWidth: 951, clientHeight: 669 }, body: {}, visibilityState: 'visible',
    elementFromPoint: () => ({}), querySelector: q => q.startsWith('meta') ? meta : null,
  };
  const recovery = duoRecovery(view, () => actions.push('measure'), () => actions.push('failed'));
  t.after(() => { recovery.cancel(); delete globalThis.document; delete globalThis.window; delete globalThis.Element; });
  const resize = (inner, height) => {
    view.height = window.innerHeight = height;
    view.width = window.innerWidth = document.documentElement.clientWidth = inner ? 951 : 466;
    document.documentElement.clientHeight = inner ? 669 : 678;
    return recovery.observe(inner);
  };
  const fire = (name, event = {}) => listeners.get(name)?.(event);
  return { resize, actions, meta, fire, tick: ms => t.mock.timers.tick(ms) };
}

test('Duo 669 → 678 → 669 → 0 keeps the last layout and checks again after restoring the viewport', t => {
  const { resize, actions, meta, tick } = phone(t);
  resize(true, 669); resize(false, 678); resize(true, 669);
  assert.equal(resize(true, 0), true);
  tick(160);
  assert.equal(meta.content, original.replace('device-width', '951') + ',height=669');
  tick(80);
  assert.equal(meta.content, original);
  assert.deepEqual(actions, ['measure']);
  resize(true, 0);
  tick(1000);
  assert.deepEqual(actions, ['measure', 'failed']);
});

test('a transient zero, an ordinary keyboard, and a hidden window do not trigger a repair', t => {
  const { resize, actions, meta, tick } = phone(t);
  resize(true, 669); resize(false, 678); resize(true, 0); resize(true, 669);
  tick(160);
  resize(true, 323);
  tick(2000);
  document.visibilityState = 'hidden';
  resize(true, 0);
  tick(2000);
  assert.equal(meta.content, original);
  assert.deepEqual(actions, []);
});

test('a finger down or a scroll is not proof that clicks work', t => {
  const { resize, actions, meta, tick, fire } = phone(t);
  resize(true, 669); resize(false, 678); resize(true, 0);
  tick(160);
  fire('pointerdown'); fire('scroll');
  tick(80);
  assert.equal(meta.content, original);
  assert.equal(resize(true, 0), true);
  tick(1000);
  assert.deepEqual(actions, ['measure', 'failed']);
});

function touchPhone(t) {
  const p = phone(t);
  globalThis.Element = class {
    isConnected = true;
    closest(q) { return q.startsWith('button') ? this : null; }
    contains(node) { return node === this; }
    getBoundingClientRect() { return { left: 10, top: 10, right: 60, bottom: 60 }; }
    matches() { return false; }
    click() { p.actions.push('click'); }
  };
  const target = new Element();
  const touch = (name, overrides = {}) => {
    const point = { identifier: 4, clientX: 32, clientY: 32 };
    const event = {
      target, isTrusted: true, cancelable: true, timeStamp: 100, defaultPrevented: false,
      touches: name === 'touchend' ? [] : [point], changedTouches: [point],
      preventDefault() { this.defaultPrevented = true; }, ...overrides,
    };
    p.fire(name, event);
    return event.defaultPrevented;
  };
  p.resize(true, 669); p.resize(false, 0); p.resize(true, 0);
  return { ...p, target, touch };
}

test('two distinct taps during a zero-height outage each activate once, then native handling resumes', t => {
  const { actions, resize, tick, touch } = touchPhone(t);
  for (let n = 0; n < 2; n++) {
    touch('touchstart');
    assert.equal(touch('touchend'), true);
    assert.equal(touch('touchend'), false);
    resize(true, 0);
    tick(2000);
  }
  resize(true, 669);
  touch('touchstart');
  assert.equal(touch('touchend'), false);
  assert.deepEqual(actions, ['click', 'click']);
});

test('no activation on movement, scrolling, cancellation, long press, multi-touch or a stale target', t => {
  const { actions, target, touch } = touchPhone(t);
  for (const name of ['touchmove', 'scroll', 'touchcancel']) {
    touch('touchstart');
    touch(name, { touches: [{ identifier: 4, clientX: 32, clientY: 48 }] });
    assert.equal(touch('touchend'), false);
  }
  for (const event of [{ timeStamp: 780 }, { touches: [{}] }, { isTrusted: false }, { cancelable: false }, { target: new Element() }]) {
    touch('touchstart');
    assert.equal(touch('touchend', event), false);
  }
  touch('touchstart'); target.isConnected = false;
  assert.equal(touch('touchend'), false);
  assert.deepEqual(actions, []);
});

test('a restored hit target after unfolding avoids a reload', t => {
  const { resize, actions, tick } = phone(t);
  document.elementFromPoint = () => null;
  resize(false, 678); resize(true, 669);
  tick(160); tick(80);
  document.elementFromPoint = () => ({});
  tick(1000);
  assert.deepEqual(actions, ['measure']);
});
