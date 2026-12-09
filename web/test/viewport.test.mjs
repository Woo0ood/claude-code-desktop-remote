import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/viewport.ts', import.meta.url), 'utf8'));
const { viewportBox } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

// An iPhone 17 Pro Max: 932 points tall, the keyboard leaves 505.
const full = 932, keyboardUp = 505;

test('home-screen app, page scrolled under the fixed app by the keyboard: the app moves down to what is seen', () => {
  // From a phone: i505 v505+427 y427, and a box fixed at the top landed at -427.
  const box = viewportBox({ app: true, full, typing: true, height: keyboardUp, origin: -427 });
  assert.deepEqual(box, { height: keyboardUp, top: 427, keys: true });
});

test('home-screen app, fixed boxes already at the top of what is seen: a reported offset does not push the app down', () => {
  const box = viewportBox({ app: true, full, typing: true, height: keyboardUp, origin: 0 });
  assert.deepEqual(box, { height: keyboardUp, top: 0, keys: true });
});

test('Safari tab: the page slides under fixed boxes, and the app follows', () => {
  const box = viewportBox({ app: false, full, typing: true, height: keyboardUp, origin: -120 });
  assert.deepEqual(box, { height: keyboardUp, top: 120, keys: true });
});

test('nothing focused: a keyboard-short report does not shrink an installed app', () => {
  const box = viewportBox({ app: true, full, typing: false, height: 590, origin: 0 });
  assert.deepEqual(box, { height: full, top: 0, keys: false });
});

test('a fixed box below the top never pulls the app above the screen', () => {
  assert.equal(viewportBox({ app: true, full, typing: true, height: keyboardUp, origin: 30 }).top, 0);
});
