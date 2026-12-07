return {
  href: location.href,
  document: performance.timeOrigin,
  entry: window.navigation?.currentEntry?.key || '',
};
