// Match the suffix and quote handling of the server's fileReference.
export function filePath(reference: string): string {
  const path = reference.trim().replace(/^["'`]|["'`]$/g, '');
  const match = /^(.*?):\d+(?::\d+)?$/.exec(path);
  return match && !/^[a-z]:$/i.test(match[1]!) ? match[1]! : path;
}

export const fileName = (path: string) => path.split(/[\\/]/).pop() || path;
export const isHTML = (reference: string) => /\.html?$/i.test(filePath(reference));

// Keep these in sync with previewImageTypes and previewTextExtensions in internal/httpapi/files.go.
const sentViewExtensions = new Set((
  'png jpg jpeg gif webp svg bmp ico md markdown txt log json jsonl yaml yml toml ini cfg ' +
  'csv tsv js mjs cjs ts tsx jsx py rb go rs java c h cpp cs php sh bash ps1 bat sql html htm css scss xml env gitignore diff patch'
).split(' '));

export function canViewSent(reference: string): boolean {
  const name = fileName(filePath(reference)), dot = name.lastIndexOf('.');
  return dot < 0 || sentViewExtensions.has(name.slice(dot + 1).toLowerCase());
}

export const sentFileURL = (id: string, path: string) =>
  `/api/sent-file?session=${encodeURIComponent(id)}&path=${encodeURIComponent(path)}`;
