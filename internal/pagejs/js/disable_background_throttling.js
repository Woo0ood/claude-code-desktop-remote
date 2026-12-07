return (function(id){ const {webContents}=process.mainModule.require('electron');
          const w=webContents.fromId(id); if(w && w.setBackgroundThrottling) w.setBackgroundThrottling(false); return 1; })(arguments[0]);
