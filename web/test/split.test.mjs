import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

const source = stripTypeScriptTypes(readFileSync(new URL('../src/domain/split.ts', import.meta.url), 'utf8'));
const split = await import(`data:text/javascript,${encodeURIComponent(source)}`);

test('a 683px main area fits two columns at the 320px minimum', () => {
  assert.equal(split.MIN_W, 320);
  assert.equal(split.maxCols(683, 6), 2);   // Duo inner 951 wide with the 268px session sidebar open
  assert.equal(split.maxCols(658, 6), 2);   // 2 * (320 + 6) + 6
  assert.equal(split.maxCols(657, 6), 1);
});

test('opening to the right adds a column when the capacity allows and falls back to a row otherwise', () => {
  const base = split.single('a');
  const other = { key: 'other', kind: 'session', id: 'b' };
  const right = split.open(base, other, 'right', 2);
  assert.equal(right.cols.length, 2);
  assert.deepEqual(right.cols.map(col => col.cells.length), [1, 1]);
  assert.equal(split.shown(right, 2).length, 2);
  assert.equal(split.shown(right, 1).length, 1);
  const narrow = split.open(base, other, 'right', 1);
  assert.equal(narrow.cols.length, 1);
  assert.deepEqual(narrow.cols.map(col => col.cells.length), [2]);
  const below = split.open(base, other, 'below', 2);
  assert.equal(below.cols.length, 1);
  assert.deepEqual(below.cols.map(col => col.cells.length), [2]);
});
