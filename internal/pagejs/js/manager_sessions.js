const [candidate] = arguments;
const isProxy = process.mainModule.require('node:util').types.isProxy;
// Read data descriptors, including class methods on prototypes. Accessors
// and proxies can execute application code even when only reading a property.
function dataProperty(object, name) {
  for (let current = object; current !== null; current = Object.getPrototypeOf(current)) {
    if (isProxy(current)) return undefined;
    const descriptor = Object.getOwnPropertyDescriptor(current, name);
    if (descriptor) return Object.hasOwn(descriptor, 'value') ? descriptor.value : undefined;
  }
}
try {
  if (!candidate || typeof candidate !== 'object' || isProxy(candidate)) return null;
  const sessions = dataProperty(candidate, 'sessions');
  if (typeof dataProperty(candidate, 'sendMessage') !== 'function' ||
      typeof dataProperty(candidate, 'saveSession') !== 'function') return null;
  // The intrinsic checks the Map brand and bypasses a candidate's own methods.
  for (const key of Map.prototype.keys.call(sessions)) {
    if (typeof key === 'string' && key.startsWith('local_')) return sessions;
  }
} catch (_) {}
return null;
