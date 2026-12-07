return (async (key) => {
  const web = window['claude.web'];
  const sessions = web?.LocalSessions;
  // The Code tab and Cowork keep separate lists whose task IDs are unique only within the list,
  // so every task travels as "<list>:<id>". A bare ID is an older Cowork ID.
  const lists = [['code', web?.CCDScheduledTasks], ['cowork', web?.CoworkScheduledTasks]]
    .filter(([, api]) => typeof api?.getAllScheduledTasks === 'function');
  const read = await Promise.allSettled(lists.map(async ([source, api]) => ({ source, api, tasks: await api.getAllScheduledTasks() })));
  const ready = read.filter(item => item.status === 'fulfilled').map(item => item.value);
  if (!ready.length && read.length) throw read[0].reason;
  if (key !== undefined) {
    const at = key.indexOf(':');
    const [source, id] = at > 0 ? [key.slice(0, at), key.slice(at + 1)] : ['cowork', key];
    const task = ready.find(list => list.source === source)?.tasks.find(task => task.id === id);
    return task ? { enabled: task.enabled, canChange: !task.migratedToRemote && !task.migratedToRemoteAt } : null;
  }
  const tasks = ready.flatMap(({ source, api, tasks }) => tasks.map(task => ({ source, api, task })));
  if (!tasks.length) return [];
  const date = value => {
    const ms = typeof value === 'string' ? Date.parse(value) : value;
    return Number.isFinite(ms) && Math.abs(ms) <= 8.64e15 ? ms : null;
  };
  const resultRank = { unknown: 0, missed: 1 };
  function addRun(runs, run) {
    let match = run.sessionId && runs.find(existing => existing.sessionId === run.sessionId);
    if (!match) {
      let closest = 2 * 60_000;
      for (const existing of runs) {
        // Distinct session IDs identify separate runs, even when started close together.
        if (run.sessionId && existing.sessionId) continue;
        const gap = Math.abs(existing.at - run.at);
        if (gap > closest) continue;
        match = existing;
        closest = gap;
      }
    }
    if (!match) {
      runs.push(run);
      return;
    }
    if (!match.sessionId && run.sessionId) match.at = run.at;
    if ((resultRank[run.result] ?? 2) > (resultRank[match.result] ?? 2)) match.result = run.result;
    match.sessionId ??= run.sessionId;
    match.summary ??= run.summary;
  }

  // The task snapshot carries lastRunAt, while scheduled Code sessions carry the task ID.
  const snapshot = tasks.some(({ task }) => date(task.lastRunAt) !== null)
    ? await sessions?.getSessionList?.().catch(() => null)
    : null;
  const byTask = new Map();
  for (const session of snapshot?.sessions ?? []) {
    const at = date(session.createdAt);
    if (!session.scheduledTaskId || at === null) continue;
    const result = session.isRunning ? 'running'
      : session.error ? 'failed'
      : session.lastTurnStopped ? 'stopped'
      : session.postTurnSummary?.status_category === 'blocked' ? 'waiting'
      : 'unknown';
    const runs = byTask.get(session.scheduledTaskId) ?? [];
    addRun(runs, { at, sessionId: session.sessionId, result, summary: session.postTurnSummary?.status_detail?.slice(0, 240) || null });
    byTask.set(session.scheduledTaskId, runs);
  }

  return Promise.all(tasks.map(async ({ source, api, task }) => {
    const lastAt = date(task.lastRunAt);
    const runs = [...(byTask.get(task.id) ?? [])];
    const history = task.watcherDescription !== undefined || task.watcherMcpTools !== undefined
      ? (await api.getWatcherHistory?.(task.id).catch(() => null)) ?? null
      : [];
    for (const row of history ?? []) {
      const at = date(row.ts);
      if (at === null || !(row.sessionId || row.status || row.error || row.proceed === false)) continue;
      const result = row.error ? 'failed' : row.proceed === false && !row.sessionId ? 'skipped' : 'unknown';
      addRun(runs, { at, sessionId: row.sessionId || null, result, summary: row.summary?.slice(0, 240) || null });
    }
    for (const missed of [...(task.missedRuns ?? []), task.didNotRun]) {
      const at = date(missed?.time);
      if (at !== null) addRun(runs, { at, result: 'missed', sessionId: null, summary: null });
    }
    if (lastAt !== null) addRun(runs, { at: lastAt, result: 'unknown', sessionId: null, summary: null });
    runs.sort((a, b) => b.at - a.at);
    return {
      id: source + ':' + task.id, source, name: task.displayName || task.id, prompt: task.prompt ?? null,
      description: task.description || null, cwd: task.cwd || null,
      schedule: task.cronHumanReadable ?? null, fireAt: date(task.fireAt), nextAt: date(task.nextRunAt),
      enabled: task.enabled, canChange: !task.migratedToRemote && !task.migratedToRemoteAt,
      historyUnavailable: history === null || (lastAt !== null && (!snapshot || snapshot.archivedPending === true)),
      runs: runs.slice(0, 5),
    };
  }));
})(arguments[0]);
