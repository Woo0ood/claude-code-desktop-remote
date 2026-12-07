if (!managerSessions(this)) return false;
if (managerSessions(Object.getOwnPropertyDescriptor(globalThis, '__ccdrLSM')?.value)) return true;
Object.defineProperty(globalThis, '__ccdrLSM', {
  value: this, writable: true, configurable: true, enumerable: true,
});
return true;
