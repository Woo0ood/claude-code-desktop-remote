return (async (id) => {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.getSession !== 'function') return { missing: 'getSession' };
  const rows = await sessions.getSessionCliMcpServers();
  const inventory = rows.find(row => row.sessionId === id)?.localMcpServers ?? [];
  // The inventory has names and tools. The matching Code session carries connection reports.
  const snapshot = await sessions.getSession(id);
  const connectors = new Map();
  const internal = new Set(inventory.filter(server => server.isInternal).map(server => server.name));
  for (const server of inventory) {
    if (!internal.has(server.name)) {
      connectors.set(server.name, { name: server.name, status: 'unknown', toolCount: server.tools?.length ?? null });
    }
  }
  for (const server of snapshot?.sdkMcpServers ?? []) {
    if (internal.has(server.name) || server.isInternal) {
      connectors.delete(server.name);
      continue;
    }
    const signIn = server.signInInTerminalOnly || server.signInPromptUp;
    const status = signIn ? 'signIn'
      : ['connected', 'failed', 'disabled'].includes(server.status) ? server.status : 'unknown';
    const toolCount = Number.isInteger(server.toolCount) && server.toolCount >= 0
      ? server.toolCount : connectors.get(server.name)?.toolCount ?? null;
    connectors.set(server.name, { name: server.name, status, toolCount });
  }
  return { connectors: [...connectors.values()] };
})(arguments[0]);
