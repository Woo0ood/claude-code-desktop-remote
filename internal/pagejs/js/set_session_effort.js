const [id, effort] = arguments;
return (async function () {
  try {
    await window['claude.web'].LocalSessions.setEffort(id, effort);
    return 'OK';
  } catch (e) {
    return 'THREW:' + String((e && e.message) || e).replace(/^Error invoking remote method '[^']*': /, '').slice(0, 200);
  }
})();
