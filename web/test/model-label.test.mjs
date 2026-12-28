import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/format.ts', import.meta.url), 'utf8'));
const { modelLabel } = await import(`data:text/javascript,${encodeURIComponent(source)}`);

const labels = { 'claude-fable-5': 'deepseek-v4.1-flash' };

test('a session model reads the name CC Switch set for it, with [1m] or a date suffix', () => {
  assert.equal(modelLabel('claude-fable-5[1m]', labels), 'deepseek-v4.1-flash');
  assert.equal(modelLabel('claude-fable-5-20260101[1m]', labels), 'deepseek-v4.1-flash');
});

test('models without an override keep their own name', () => {
  assert.equal(modelLabel('claude-opus-5[1m]', labels), 'Opus 5');
  assert.equal(modelLabel('custom-model', labels), 'custom-model');
  assert.equal(modelLabel(null, labels), '');
});
