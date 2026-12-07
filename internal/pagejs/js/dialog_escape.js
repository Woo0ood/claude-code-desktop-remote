const [wcID, proof] = arguments;
return (async function () {
  const wc = process.mainModule.require('electron').webContents.fromId(wcID);
  if (!wc || wc.isDestroyed?.()) return 'changed';
  const state = await wc.executeJavaScript(proof, true);
  if (state !== 'ready') return state;
  try {
    wc.sendInputEvent({type:'keyDown', keyCode:'Escape'});
    wc.sendInputEvent({type:'keyUp', keyCode:'Escape'});
  } catch {
    return 'uncertain';
  }
  return 'clicked';
})();
