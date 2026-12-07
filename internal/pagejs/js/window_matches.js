const [expected] = arguments;
return location.href === expected.href
  && performance.timeOrigin === expected.document
  && (window.navigation?.currentEntry?.key || '') === expected.entry;
