const [id, on] = arguments;
return (async function () {
  try {
    await window['claude.web'].LocalSessions.setFastMode(id, on);
    return 'OK';
  } catch (e) {
    return 'THREW:' + String((e && e.message) || e).slice(0, 200);
  }
})();
