const [id] = arguments;
const pid = typeof process === 'object' && process.pid;
const started = globalThis.performance?.timeOrigin;
const result = {managerKnown: false, known: false, uuids: [], pending: 0, process: pid && started ? String(pid) + ':' + String(started) : ''};
try {
  const sessions = managerSessions(Object.getOwnPropertyDescriptor(globalThis, '__ccdrLSM')?.value);
  if (!sessions) return result;
  result.managerKnown = true;
  const session = sessions.get(id);
  if (!session) return result;
  const lists = [session.deferredSends, session.heldSteers?.entries, session.heldAcrossLoss];
  const add = (uuid) => {
    result.pending++;
    if (uuid) result.uuids.push(String(uuid));
  };
  for (const list of lists) {
    if (list == null) continue;
    if (!Array.isArray(list)) return result;
    list.forEach((entry) => add(entry?.msg?.uuid));
  }
  if (session.heldTurnStarts != null) {
    if (typeof session.heldTurnStarts.forEach !== 'function') return result;
    session.heldTurnStarts.forEach((_, uuid) => add(uuid));
  }
  const stream = session.inputStream;
  if (stream != null) {
    if (typeof stream.pendingMessages !== 'function') return result;
    const messages = stream.pendingMessages();
    if (!Array.isArray(messages)) return result;
    messages.forEach((message) => add(message?.uuid));
  }
  result.known = lists.some(Array.isArray) || session.heldTurnStarts != null || stream != null;
} catch (_) {
  // A partial result can identify a held UUID but cannot prove absence.
}
return result;
