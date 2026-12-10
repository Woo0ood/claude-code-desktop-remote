import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import test from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { transformWithOxc } from 'vite';

const src = new URL('../src/', import.meta.url);
const changes = new URL('features/changes/changes.tsx', src).href;
const sources = new Map(await Promise.all([
  'features/changes/changes.tsx', 'features/changes/patch.tsx', 'ui/button.tsx', 'ui/icon.tsx', 'ui/tip.tsx', 'ui/collapse.tsx', 'ui/linger.ts', 'api/errors.ts',
].map(async name => {
  const url = new URL(name, src);
  const { code } = await transformWithOxc(readFileSync(url, 'utf8'), name, { jsx: { runtime: 'automatic' } });
  return [url.href, code];
})));

// The server renderer has no event loop for components. Keep the list's hook
// state between renders and invoke the handlers from its actual JSX elements.
const react = import.meta.resolve('react');
const hookModule = 'data:text/javascript,' + encodeURIComponent(`
  export { memo, useEffect, useRef } from ${JSON.stringify(react)};
  const state = [];
  let index = 0;
  export function beginRender() { index = 0; }
  export function useState(initial) {
    const slot = index++;
    if (!(slot in state)) state[slot] = initial;
    return [state[slot], next => { state[slot] = typeof next === 'function' ? next(state[slot]) : next; }];
  }
  export const useMemo = factory => factory();
  export const useCallback = callback => callback;
`);
const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL === changes && specifier === 'react') return next(hookModule, context);
    if (context.parentURL?.startsWith(src.href) && specifier.startsWith('.')) {
      for (const suffix of ['', '.ts', '.tsx', '/index.ts']) {
        const url = new URL(specifier + suffix, context.parentURL);
        if (existsSync(url) && /\.(ts|tsx|json|css)$/.test(url.pathname)) return next(url.href, context);
      }
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (sources.has(url)) return { format: 'module', source: sources.get(url), shortCircuit: true };
    if (url.startsWith(src.href) && url.endsWith('.json')) {
      return { format: 'module', source: 'export default ' + readFileSync(new URL(url), 'utf8'), shortCircuit: true };
    }
    if (url.startsWith(src.href) && url.endsWith('.css')) return { format: 'module', source: '', shortCircuit: true };
    return next(url, context);
  },
});
const { FileList } = await import(changes);
const { beginRender } = await import(hookModule);
hooks.deregister();

test('changed files render 200 at a time and keep the expanded row open', () => {
  const files = Array.from({ length: 401 }, (_, i) =>
    ({ path: `src/file-${i}.txt`, status: 'added', additions: 1, deletions: 0 }));
  const render = () => {
    beginRender();
    let body;
    function CaptureList() {
      body = FileList.type({ files, detail: file => createElement('p', null, 'Diff for ' + file.path) });
      return body;
    }
    const html = renderToStaticMarkup(createElement(CaptureList));
    const [list, more] = body.props.children;
    return { rows: list.props.children, more, html };
  };
  const rowCount = html => (html.match(/<li>/g) ?? []).length;

  const first = render();
  assert.equal(rowCount(first.html), 200);
  assert.match(first.html, /Show 200 more/);
  first.rows[0].props.toggle(files[0].path);
  const expanded = render();
  assert.match(expanded.html, /Diff for src\/file-0\.txt/);
  expanded.more.props.onClick();

  const second = render();
  assert.equal(rowCount(second.html), 400);
  assert.match(second.html, /Diff for src\/file-0\.txt/);
  assert.match(second.html, /Show 1 more/);
  second.more.props.onClick();
  const last = render();
  assert.equal(rowCount(last.html), 401);
  assert.equal(last.more, false);
});
