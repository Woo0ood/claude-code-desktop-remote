const [info] = arguments;
const LS = window['claude.web']?.LocalSessions;
return (async () => {
  if (typeof LS?.start !== 'function') return { missing: 'start' };
  try {
    const result = await LS.start(info);
    return { sessionId: result?.sessionId };
  } catch (e) {
    const why = String(e?.message ?? e);
    if (/trust_required|WorkspaceTrustError/.test(why)) return { trust: true };
    return /timed?\s*out|timeout/i.test(why) ? {} : { refused: true };
  }
})();
