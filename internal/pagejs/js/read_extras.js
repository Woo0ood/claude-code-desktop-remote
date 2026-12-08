var id = arguments[0];
return (async function(){
  var L=window['claude.web'] && window['claude.web'].LocalSessions; if(!L || typeof L.getSession!=='function') return 'null';
  var s=await L.getSession(id); if(!s) return 'null';
  var text=function(v,n){ return typeof v==='string'?v.slice(0,n):''; }, num=function(v){ return typeof v==='number'&&isFinite(v)?v:0; };
  return JSON.stringify({ prs:(s.prs||[]).slice(0,8).map(function(p){ return { number:p.prNumber, repo:p.repo, url:p.url, state:p.state, branch:p.branch }; }),
    chips:(s.backgroundTaskSuggestions||[]).filter(function(c){ return c.offer!==true; }).slice(0,12).map(function(c){ return { id:c.id, title:c.title, about:c.tldr||'', prompt:String(c.prompt||'').slice(0,4000), worktree:!!c.useWorktree, fork:c.context==='fork' }; }),
    permissionMode:s.permissionMode,
    // Claude Desktop's banners: a side session that never started, and a CLI session imported but not yet resumed here.
    retryStart:!!s.canRetryStart, importUnconfirmed:!!s.importedUnconfirmed, error:text(s.error,600),
    artifacts:(s.publishedArtifacts||[]).slice(-30).map(function(a){ return { url:text(a.url,500), title:text(a.title,200), updatedAt:num(a.updatedAt) }; }),
    loops:(s.loops||[]).concat(s.listedLoops||[]).slice(0,20).map(function(l){ return { id:text(l.id,80), prompt:text(l.prompt,500), cron:text(l.cron,80), schedule:text(l.humanSchedule,120), nextRunAt:num(l.nextRunAt), recurring:l.recurring!==false }; }),
    receipts:(s.peerReceipts||[]).slice(-50).map(function(r){ return { toolUseId:text(r.toolUseId,120).replace(/_desktop$/,''), delivery:text(r.delivery,30), readAt:num(r.readAt) }; }) });
})();
