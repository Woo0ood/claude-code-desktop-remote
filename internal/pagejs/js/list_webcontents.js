return (function(){const{webContents}=process.mainModule.require('electron');return JSON.stringify(webContents.getAllWebContents().map(w=>({id:w.id,url:w.getURL()})))})();
