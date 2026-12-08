var ids = arguments[0];
return (async function(){
  var L=window['claude.web'] && window['claude.web'].LocalSessions;
  if(!L || typeof L.respondToToolPermission!=='function') return 'null';
  var out={};
  await Promise.all(ids.map(async function(id){
    try{ var s=await L.getSession(id); if(!s) return;
      out[id]=(s.pendingToolPermissions||[]).map(function(p){ return { requestId:p.requestId, cliToolUseId:p.cliToolUseId, toolName:p.toolName, input:p.input||{}, suggestions:p.suggestions||[], onlyOnCard:!!p.onlyOnCard }; });
      // A start_session "offer" holds the turn until the user picks New session or Do it here.
      if(!out[id].length) (s.backgroundTaskSuggestions||[]).forEach(function(c){ if(c&&c.offer===true&&c.accepted!==true&&c.briefFilled!==true&&c.id) out[id].push({ offer:true, requestId:String(c.id), toolName:'', input:{ title:String(c.title||''), asked:String(c.asked||'').slice(0,2000) }, suggestions:[] }); });
      if(!out[id].length && ['pendingRefusalFallbackPrompt','pendingAutoModeServerFallbackPrompt','pendingLanyardConsent','pendingViolinBowPrompt','pendingCwdTrustPrompt'].some(function(k){ return !!s[k]; })) out[id]=[{ other:true, requestId:'other', toolName:'', input:{}, suggestions:[] }]; }catch(e){}
  }));
  return JSON.stringify(out);
})();
