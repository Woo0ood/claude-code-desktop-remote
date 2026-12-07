return (async function(){
  var LS=window['claude.web'] && window['claude.web'].LocalSessions; if(!LS) return 'NO_BRIDGE';
  var model=null; try{ model=localStorage.getItem('default-model'); }catch(e){}
  var effort=null; try{ effort=await LS.getDefaultEffort(); }catch(e){}
  return JSON.stringify({ model:model||null, effort:effort||null });
})();
