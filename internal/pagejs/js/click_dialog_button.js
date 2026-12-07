const [key, expected, label, index] = arguments;
const state = readDialog(key, 'nodes');
if (state.status !== 'present') return state.status;
if (state.identity !== expected || state.buttons[index] !== label) return 'changed';
const button = state.nodes[index];
if (!button?.isConnected) return 'changed';
if (button.disabled || button.matches?.(':disabled') || button.getAttribute('aria-disabled') === 'true') return 'disabled';
try {
  button.click();
} catch {
  return 'uncertain';
}
return 'clicked';
