const electron = process.mainModule.require('electron');
const roots = [];
try {
  Map.prototype.forEach.call(electron.ipcMain._invokeHandlers, fn => roots.push(fn));
} catch (_) {}
for (const emitter of [electron.ipcMain, electron.app, process]) {
  try {
    for (const event of emitter.eventNames()) {
      for (const listener of emitter.listeners(event)) roots.push(listener);
    }
  } catch (_) {}
}
return roots;
