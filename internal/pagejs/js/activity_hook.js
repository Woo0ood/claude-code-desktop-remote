return (function(){
          if (window.__ccdrActivityHooked === 2) return 1;
          window.__ccdrActivityHooked = 2; window.__ccdrLastKey = 0; window.__ccdrLastPointer = 0;
          var editable=function(el){
            for (var n=el, i=0; n && i<6; n=n.parentElement, i++) {
              if (n.isContentEditable) return true;
              var t=(n.tagName||'').toUpperCase();
              if (t==='INPUT' || t==='TEXTAREA') return true;
            }
            return false;
          };
          var k=function(e){ if(e.isTrusted && e.target && editable(e.target)) window.__ccdrLastKey=Date.now(); };
          document.addEventListener('keydown', k, true);
          document.addEventListener('input', k, true);
          document.addEventListener('compositionupdate', k, true);
          return 1; })();
