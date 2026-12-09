import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/viewport.ts', import.meta.url), 'utf8'));
const { viewportBox } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

// An iPhone 17 Pro Max: 932 points tall, a keyboard with its bar leaves 514.
const full = 932, keyboardUp = 514;

test('Safari tab: the page stays full height and slides, so the app follows the slide', () => {
  const box = viewportBox({ app: false, full, inner: full, typing: true, height: keyboardUp, offsetTop: 120 });
  assert.deepEqual(box, { height: keyboardUp, top: 120, keys: true });
});

test('home-screen app: the page itself shrank to above the keyboard, so an offset would count twice', () => {
  const box = viewportBox({ app: true, full, inner: keyboardUp, typing: true, height: keyboardUp, offsetTop: 68 });
  assert.deepEqual(box, { height: keyboardUp, top: 0, keys: true });
});

test('an offset never moves the app past the bottom of the page', () => {
  const box = viewportBox({ app: true, full, inner: 600, typing: true, height: keyboardUp, offsetTop: 200 });
  assert.equal(box.top, 600 - keyboardUp);
});

test('nothing focused: a keyboard-short report does not shrink or move an installed app', () => {
  const box = viewportBox({ app: true, full, inner: 590, typing: false, height: 590, offsetTop: 40 });
  assert.deepEqual(box, { height: full, top: 0, keys: false });
});
