function rowTitle(button) {
  if (!button) return '';
  function text(node) {
    if (node.nodeType === 3 || node.nodeType === 4) return node.textContent;
    if (node.nodeType !== 1 || node.matches('.sr-only,[role=tooltip],[hidden],[aria-hidden="true"],[data-find-omitted]')) return '';
    return Array.from(node.childNodes, text).join('');
  }
  return Array.from(button.childNodes, text).join('');
}

var rows=Array.from(document.querySelectorAll('[data-row-key]'));
var group='(none)', out=[], groups=[];
rows.forEach(function(r){
  var key=r.getAttribute('data-row-key')||'';
  if(key.indexOf('label:')===0){
    if(/^label:(showmore|fetchmore)/.test(key)) return;
    var lb=r.querySelector('[data-row-main-button]')||r;
    group=(lb.textContent||'').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g,'').trim().slice(0,60)||key.replace('label:','');
    groups.push({key:key,name:group});
    return;
  }
  if(key.indexOf('code:')!==0) return;
  var b=r.querySelector('[data-row-main-button]');
  var status='';
  Array.from(r.querySelectorAll('[aria-label]')).forEach(function(e){
    var l=(e.getAttribute('aria-label')||'').trim();
    if(!status && /^(idle|running|awaiting input|unread|browser open|archived|error)/i.test(l)) status=l;
  });
  out.push({
    id:key.replace('code:',''),
    title:(rowTitle)(b).trim().replace(/^Running\s+/,'').slice(0,90),
    status:status,
    awaiting:/awaiting input/i.test(status),
    running:/^running/i.test(status),
    unread:/^unread/i.test(status),
    errored:/^error/i.test(status),
    archived:/^archived/i.test(status),
    group:group
  });
});
return JSON.stringify({sessions:out,groups:groups,blocker:readDialog('', 'snapshot'),active:location.href.split('/').pop()});
