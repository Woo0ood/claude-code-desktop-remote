var ids=arguments[0];
return (async function(){
  var LS=window['claude.web'] && window['claude.web'].LocalSessions;
  if(!LS || typeof LS.getSession!=='function') return '{}';
  var o={};
  var text=function(v){ return typeof v==='string' ? v.slice(0,500) : ''; };
  await Promise.all(ids.map(function(id){
    return LS.getSession(id).then(function(s){
      if(!s) return;
      // The summary Claude Code writes when a turn ends; Claude Desktop builds its own notices from it.
      var p=s.postTurnSummary, summary=null;
      if(p && typeof p==='object' && typeof p.summarizes_uuid==='string' && p.summarizes_uuid){
        summary={category:text(p.status_category), detail:text(p.status_detail), action:text(p.needs_action),
          turn:text(p.summarizes_uuid), asksUser:p.asks_user===true};
      }
      // A question Claude Desktop answers in the session can outlast the turn (a folder to trust), and its sidebar dot does not show it.
      var asks=!!(s.pendingCwdTrustPrompt || s.pendingRefusalFallbackPrompt || s.pendingAutoModeServerFallbackPrompt ||
        (s.backgroundTaskSuggestions||[]).some(function(c){ return c && c.offer===true && c.accepted!==true && c.briefFilled!==true; }));
      o[id]={running:!!s.isRunning, summary:summary, asks:asks};
    }, function(){});
  }));
  return JSON.stringify(o);
})();
