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
      // Claude Code's own dialogs that Desktop answers in the session: a refused message, auto mode's safety check, a folder to trust.
      if(!out[id].length){ var d=null, r=s.pendingRefusalFallbackPrompt, a=s.pendingAutoModeServerFallbackPrompt, c=s.pendingCwdTrustPrompt;
        if(r&&r.promptId) d={ kind:'refusal', id:r.promptId, originalModel:String(r.originalModel||''), fallbackModel:String(r.fallbackModel||''), category:String(r.apiRefusalCategory||'') };
        else if(a&&a.promptId) d={ kind:'autoMode', id:a.promptId, title:String(a.title||''), paragraphs:(a.paragraphs||[]).map(String).slice(0,8), helpUrl:String(a.helpUrl||''), gatewayHost:String(a.gatewayHost||'') };
        else if(c&&c.promptId) d={ kind:'trust', id:String(c.promptId), directory:String(c.directory||''), sources:(Array.isArray(c.sources)?c.sources:[]).map(function(x){ return typeof x==='string'?x:JSON.stringify(x); }).slice(0,8) };
        if(d) out[id]=[{ dialog:true, requestId:String(d.id), toolName:'', input:d, suggestions:[] }]; }
      if(!out[id].length && ['pendingRefusalFallbackPrompt','pendingAutoModeServerFallbackPrompt','pendingLanyardConsent','pendingViolinBowPrompt','pendingCwdTrustPrompt'].some(function(k){ return !!s[k]; })) out[id]=[{ other:true, requestId:'other', toolName:'', input:{}, suggestions:[] }]; }catch(e){}
  }));
  return JSON.stringify(out);
})();
