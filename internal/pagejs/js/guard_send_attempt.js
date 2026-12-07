const [action, token, retentionMs] = arguments;
const key = Symbol.for('ccdr.sendAttempts');
let attempts = globalThis[key];

if (action === 'reserve') {
  if (!attempts) {
    attempts = new Map();
    Object.defineProperty(globalThis, key, { value: attempts });
  }
  const now = performance.now();
  for (const [id, attempt] of attempts) {
    if (attempt.expires <= now) attempts.delete(id);
  }
  if (attempts.has(token)) return { reserved: false };
  attempts.set(token, { expires: now + retentionMs, state: 'reserved' });
  const pid = process.pid;
  const started = performance.timeOrigin;
  return { reserved: true, process: pid && started ? String(pid) + ':' + String(started) : '' };
}

const attempt = attempts?.get(token);
const current = attempt && attempt.expires > performance.now();
if (action === 'recover') {
  if (!current) return '';
  // Fence the old evaluation before reporting that it never entered the bridge.
  if (attempt.state === 'reserved') attempt.state = 'never-started';
  return attempt.state;
}

if (attempt?.state === 'started' || attempt?.state === 'finished') return { threw: true };
if (!current || attempt.state !== 'reserved') return { unwritten: true };
attempt.state = 'started';
return (async () => {
  try {
    return await run();
  } finally {
    attempt.state = 'finished';
  }
})();
