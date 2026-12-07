var ids = arguments[0];
return (async function(){
  var L=window['claude.web'] && window['claude.web'].LocalSessions;
  if(!L || typeof L.respondToToolPermission!=='function') return 'null';
  var out={};
  await Promise.all(ids.map(async function(id){
    try{ var s=await L.getSession(id); if(!s) return;
      out[id]=(s.pendingToolPermissions||[]).map(function(p){ return { requestId:p.requestId, cliToolUseId:p.cliToolUseId, toolName:p.toolName, input:p.input||{}, suggestions:p.suggestions||[], onlyOnCard:!!p.onlyOnCard }; });
      if(!out[id].length && ['pendingRefusalFallbackPrompt','pendingAutoModeServerFallbackPrompt','pendingLanyardConsent','pendingViolinBowPrompt','pendingCwdTrustPrompt'].some(function(k){ return !!s[k]; })) out[id]=[{ other:true, requestId:'other', toolName:'', input:{}, suggestions:[] }]; }catch(e){}
  }));
  return JSON.stringify(out);
})();
