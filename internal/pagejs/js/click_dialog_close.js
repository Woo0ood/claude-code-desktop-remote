const [key, expected] = arguments;
const state = readDialog(key, 'nodes');
if (state.status !== 'present') return state.status;
if (state.identity !== expected) return 'changed';
const want = /^(close|dismiss|cancel|not now|no thanks|skip)$/i;
for (const button of state.all) {
  if (!button.isConnected || button.disabled || button.matches?.(':disabled') ||
      button.getAttribute('aria-disabled') === 'true') continue;
  if (want.test((button.getAttribute('aria-label') || '').trim()) || want.test((button.textContent || '').trim())) {
    try {
    button.click();
  } catch {
    return 'uncertain';
  }
    return 'clicked';
  }
}
return 'none';
