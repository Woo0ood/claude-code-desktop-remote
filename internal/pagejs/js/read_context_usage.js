async function readContext([id]) {
  const sessions = window['claude.web'].LocalSessions;
  const context = await sessions.getContextUsageSummary?.(id) ?? await sessions.getContextUsage(id);
  if (!context || !Number.isFinite(context.totalTokens) || context.totalTokens < 0 ||
      !Number.isFinite(context.rawMaxTokens) || context.rawMaxTokens <= 0) return null;

  // The other kinds include space that is still free or reserved for compaction.
  const breakdown = (Array.isArray(context.categories) ? context.categories : [])
    .filter(c => c?.kind === 'used' && typeof c.name === 'string' && c.name && Number.isFinite(c.tokens) && c.tokens > 0)
    .sort((a, b) => b.tokens - a.tokens)
    .slice(0, 6)
    .map(c => ({ name: c.name, tokens: c.tokens }));
  return { used: context.totalTokens, limit: context.rawMaxTokens, breakdown, autoCompact: context.isAutoCompactEnabled === true,
    threshold: Number.isFinite(context.autoCompactThreshold) && context.autoCompactThreshold > 0 ? context.autoCompactThreshold : 0 };
}
return readContext(Array.from(arguments));
