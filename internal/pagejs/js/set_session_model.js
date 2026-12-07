const [id, model] = arguments;
return (async function () {
  const LS = window['claude.web'].LocalSessions;
  try {
    await LS.setModel(id, model);
    return 'OK';
  } catch (e) {
    return 'THREW:' + String((e && e.message) || e).replace(/^Error invoking remote method '[^']*': /, '').slice(0, 200);
  }
})();
