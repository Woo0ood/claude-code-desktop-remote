async function readPlan() {
  const failed = { windows: [], unavailable: 'REQUEST_FAILED' };
  if (window.location.origin !== 'https://' + 'claude' + '.ai') return failed;
  const org = /(?:^|;\s*)lastActiveOrg=([0-9a-f-]{36})(?=;|$)/.exec(document.cookie)?.[1];
  if (!org) return { windows: [], unavailable: 'NO_ORGANIZATION' };

  let plan;
  try {
    const response = await fetch('/api/organizations/' + org + '/usage', {
      credentials: 'include', redirect: 'error', signal: AbortSignal.timeout(12_000),
    });
    if (!response.ok) return failed;
    plan = await response.json();
  } catch {
    return failed;
  }
  if (!plan || typeof plan !== 'object' || Array.isArray(plan)) return failed;

  const windowOf = (id, label, percent, resetsAt) => {
    if (!Number.isFinite(percent) || percent < 0 || percent > 100) return null;
    const date = typeof resetsAt === 'string' && Number.isFinite(Date.parse(resetsAt)) ? resetsAt : null;
    return { id, label, percent, resetsAt: date };
  };
  const scoped = new Map();
  const scopedNames = new Set();
  for (const limit of Array.isArray(plan.limits) ? plan.limits : []) {
    if (limit?.kind !== 'weekly_scoped' || limit.is_active === false) continue;
    const displayName = limit.scope?.model?.display_name;
    if (typeof displayName !== 'string' || !displayName.trim()) continue;
    const name = displayName.trim();
    const group = typeof limit.group === 'string' ? limit.group : '';
    const id = 'weekly:' + (group ? group + ':' : '') + name;
    const window = windowOf(id, 'Weekly · ' + name, limit.percent, limit.resets_at);
    if (!window) continue;
    scoped.set(id, window);
    scopedNames.add(name.toLowerCase().replace(/^claude\s+/, ''));
  }

  const base = [
    ['five_hour', '5-hour'],
    ['seven_day', 'Weekly (all models)'],
    ...(!scopedNames.has('sonnet') ? [['seven_day_sonnet', 'Weekly · Sonnet']] : []),
    ...(!scopedNames.has('opus') ? [['seven_day_opus', 'Weekly · Opus']] : []),
  ];
  const windows = base.map(([id, label]) => windowOf(id, label, plan[id]?.utilization, plan[id]?.resets_at)).filter(Boolean);
  return { windows: [...windows, ...scoped.values()] };
}
return readPlan();
