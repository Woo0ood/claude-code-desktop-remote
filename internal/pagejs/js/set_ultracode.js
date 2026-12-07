const [id, ultracode] = arguments;
return (async function () {
  try {
    await window['claude.web'].LocalSessions.applyFlagSettings(id, { ultracode });
    return 'OK';
  } catch (e) {
    return 'THREW:' + String((e && e.message) || e).replace(/^Error invoking remote method '[^']*': /, '').slice(0, 200);
  }
})();
