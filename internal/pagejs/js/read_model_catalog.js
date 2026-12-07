const manager = Object.getOwnPropertyDescriptor(globalThis, '__ccdrLSM')?.value;
if (!managerSessions(manager)) return { managerKnown: false };
const value = manager.availableCodeModelIds;
const ids = value instanceof Set ? Array.from(value) : value;
return { managerKnown: true, ids: Array.isArray(ids) ? ids.filter(id => typeof id === 'string') : null };
