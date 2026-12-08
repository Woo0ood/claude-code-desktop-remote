var id = arguments[0];
return (async function(){
  var L=window['claude.web'] && window['claude.web'].LocalSessions; if(!L || typeof L.getSession!=='function') return 'null';
  var s=await L.getSession(id); if(!s) return 'null';
  return JSON.stringify({ prs:(s.prs||[]).slice(0,8).map(function(p){ return { number:p.prNumber, repo:p.repo, url:p.url, state:p.state, branch:p.branch }; }),
    chips:(s.backgroundTaskSuggestions||[]).filter(function(c){ return c.offer!==true; }).slice(0,12).map(function(c){ return { id:c.id, title:c.title, about:c.tldr||'', prompt:String(c.prompt||'').slice(0,4000), worktree:!!c.useWorktree, fork:c.context==='fork' }; }),
    permissionMode:s.permissionMode });
})();
