const [id] = arguments;
return (async () => {
  const L = window['claude.web'].LocalSessions;
  const commands = await L.getSupportedCommands({ sessionId: id });
  return commands.map(({ name, description, argumentHint, builtin }) =>
    ({ name, description, argumentHint, builtin }));
})();
