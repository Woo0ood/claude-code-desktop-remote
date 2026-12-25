import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/viewport.ts', import.meta.url), 'utf8'));
const { viewportBox, duoViewport } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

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

test('nothing focused: a keyboard-short height is what the phone draws, so the app keeps the composer inside it', () => {
  // From a phone: i590 v590 on opening, the composer placed at 752-912 and nothing drawn past 590.
  const box = viewportBox({ app: true, full, typing: false, height: 590, origin: 0 });
  assert.deepEqual(box, { height: 590, top: 0, keys: false });
});

test('home-screen app told a height without the status bar: it still fills the screen', () => {
  assert.equal(viewportBox({ app: true, full, typing: false, height: 873, origin: 0 }).height, full);
  assert.equal(viewportBox({ app: true, full, typing: true, height: 873, origin: 0 }).height, full);
});

test('a sliver of a height for a moment does not collapse an installed app', () => {
  assert.equal(viewportBox({ app: true, full, typing: false, height: 69, origin: 0 }).height, full);
  assert.equal(viewportBox({ app: true, full, typing: false, height: 0, origin: 0 }).height, full);
});

test('a fixed box below the top never pulls the app above the screen', () => {
  assert.equal(viewportBox({ app: true, full, typing: true, height: keyboardUp, origin: 30 }).top, 0);
});

// Duo reports screen=466x678 even though the inner layout is 951x669. The keyboard starts at y=323.
const duo = { width: 951, layoutHeight: 669, inner: 669, height: 669, scale: 1, origin: 0, typing: true };

test('Duo reserves space on focus even when both resize events are missing until blur', () => {
  const fit = duoViewport();
  const idle = { ...duo, typing: false };
  assert.deepEqual(fit(idle), { height: 669, top: 0, keys: false });
  assert.deepEqual(fit(duo), { height: 321, top: 0, keys: true });
  assert.deepEqual(fit({ ...idle, inner: 323, height: 323 }), { height: 323, top: 0, keys: false });
  assert.deepEqual(fit(idle), { height: 669, top: 0, keys: false });
});

test('Duo follows either viewport and keeps the fixed origin correction during a stale resize', () => {
  const fit = duoViewport();
  assert.equal(fit({ ...duo, inner: 323 }).height, 323);
  assert.equal(fit({ ...duo, height: 287 }).height, 287);
  assert.deepEqual(fit({ ...duo, origin: -346 }), { height: 287, top: 346, keys: true });
  assert.equal(fit({ ...duo, height: 323, inner: 323 }).height, 323);
});

test('Duo handles a 14px field zoomed to 16px without ignoring or double-scaling a short viewport', () => {
  const fit = duoViewport(), scale = 16 / 14;
  const zoom = { ...duo, scale, height: 669 / scale };
  assert.equal(fit(zoom).height, 281);
  assert.equal(fit({ ...zoom, height: 323 / scale }).height, 283);
  assert.equal(fit(zoom).height, 283);
  assert.equal(fit(duo).height, 323);
  assert.equal(fit({ ...zoom, typing: false }).height, 669);
});

test('Duo ignores transient slivers, keeps the pre-keyboard layout, and resets estimates on width changes', () => {
  const fit = duoViewport();
  fit(duo);
  assert.equal(fit({ ...duo, layoutHeight: 323, height: 323, inner: 323 }).height, 323);
  assert.equal(fit({ ...duo, height: 0, inner: 69 }).height, 323);
  assert.equal(fit({ ...duo, width: 910, layoutHeight: 640, inner: 640, height: 640 }).height, 307);
});

test('Duo opens with the keyboard already up and discards stale portrait dimensions', () => {
  const fit = duoViewport();
  assert.equal(fit({ ...duo, layoutHeight: 323, inner: 323, height: 323 }).height, 323);
  assert.equal(fit({ ...duo, inner: 951, height: 951 }).height, 321);
  assert.equal(fit(duo).height, 321);
});
