import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/compact.ts', import.meta.url), 'utf8'));
const { compactSettled } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

const sys = text => ({ role: 'system', text });
const boundary = sys('Conversation compacted');
const summary = { role: 'compact', text: 'summary of the chat' };
const command = sys('<command-name>/compact</command-name>\n<command-message>compact</command-message>\n<command-args></command-args>');
const output = sys('<local-command-stdout>Compacted </local-command-stdout>');
const prompt = { role: 'user', text: 'next question' };

test('a finished compaction leaves the session idle', () => {
  assert.equal(compactSettled([prompt, { role: 'assistant', text: 'ok' }, boundary, summary, command, output]), true);
});

test('a new message after the compaction is not settled', () => {
  assert.equal(compactSettled([prompt, { role: 'assistant', text: 'ok' }]), false);
  assert.equal(compactSettled([boundary, summary, command, output, prompt]), false);
  assert.equal(compactSettled([boundary, summary, command, output, { role: 'assistant', text: 'hi' }]), false);
});

test('another local command output is not taken for a compaction', () => {
  assert.equal(compactSettled([prompt, sys('<local-command-stdout>Context usage</local-command-stdout>')]), false);
});
