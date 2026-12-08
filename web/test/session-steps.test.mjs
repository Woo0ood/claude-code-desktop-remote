import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import test from 'node:test';

const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('.ts') && specifier.startsWith('.') && !specifier.endsWith('.ts')) {
      return next(specifier + '.ts', context);
    }
    return next(specifier, context);
  },
});
const { toBlocks } = await import('../src/domain/blocks.ts');
const { stepsSummary } = await import('../src/domain/steps-summary.ts');
hooks.deregister();

const turn = (text, extra = {}) => ({ role: 'user', ts: null, text, ...extra });
const command = (id, done = false) => ({
  role: 'assistant', ts: null, tools: [{ id, name: 'Bash', input: '{}', done }],
});
const steps = (messages, cliIdle) => toBlocks(messages, cliIdle)
  .flatMap(block => block.k === 'steps' ? block.steps : []);

test('idle CLI renders every unmatched call in the last turn as unfinished', () => {
  const messages = [
    turn('old turn'), command('earlier', true),
    turn('current turn'), command('first', true),
    turn('merged prompt', { midTurn: true }),
    command('second'), turn('still queued', { queued: true }),
  ];
  const original = structuredClone(messages);
  const display = steps(messages, true);
  assert.deepEqual(display.map(({ id, done, stopped }) => ({ id, done, stopped })), [
    { id: 'earlier', done: true, stopped: undefined },
    { id: 'first', done: false, stopped: true },
    { id: 'second', done: false, stopped: true },
  ]);
  const t = (key, values) => key === 'sum.sep' ? ', ' : values ? `${key}(${values.count})` : key;
  const summary = stepsSummary(display.slice(1), t, 'en');
  assert.match(summary, /sum\.failed\(2\)/);
  assert.doesNotMatch(summary, /sum\.running/);
  assert.deepEqual(messages, original);

  const live = steps(messages, false);
  assert.equal(live[2].done, false);
  assert.equal(live[2].stopped, undefined);
  assert.match(stepsSummary(live.slice(1), t, 'en'), /sum\.running\(1\)/);
});

test('idle CLI preserves failure results and answered tools', () => {
  const result = { role: 'result', ts: null, forTools: ['failed'], text: 'exit 1', error: true };
  const answer = { role: 'answered', ts: null, forTools: ['answered'] };
  const display = steps([turn('run'), command('failed', true), command('answered', true), result, answer], true);
  assert.equal(display[0].error, true);
  assert.equal(display[0].output, 'exit 1');
  assert.ok(display.every(step => step.done && !step.stopped));
});
