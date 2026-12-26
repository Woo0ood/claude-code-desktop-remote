import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/side-chat.ts', import.meta.url), 'utf8'));
const { ownSideChatMessages } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

const msg = (ts, text) => ({ role: 'user', ts, text });
const createdAt = Date.parse('2026-12-25T10:45:31.462Z');
const inherited = [msg('2026-12-25T10:43:03.619Z', 'parent question'), msg('2026-12-25T10:43:03.627Z', 'parent reply')];
const own = [msg('2026-12-25T10:45:38.225Z', 'side question'), msg('2026-12-25T10:45:47.093Z', 'side reply')];

test('the main chat history a fork copied is hidden; the side chat keeps its own turns', () => {
  const got = ownSideChatMessages([...inherited, ...own], createdAt);
  assert.deepEqual(got.messages, own);
  assert.equal(got.cut, true);
});

test('a page with only the side chat turns is kept whole and may still have older turns', () => {
  const got = ownSideChatMessages(own, createdAt);
  assert.deepEqual(got.messages, own);
  assert.equal(got.cut, false);
});

test('a page of copied parent rows leaves nothing and stops older pages', () => {
  const got = ownSideChatMessages(inherited, createdAt);
  assert.deepEqual(got.messages, []);
  assert.equal(got.cut, true);
});

test('without a creation time nothing is dropped', () => {
  assert.deepEqual(ownSideChatMessages(inherited, undefined), { messages: inherited, cut: false });
});
