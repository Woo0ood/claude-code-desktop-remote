/** What a link in a reply points at. Null: plain text, because nothing here may follow it. */
export function refOf(href: string | undefined): { web: string } | { file: string } | { session: string } | null {
  const u = (href ?? '').trim();
  if (/^(https?:|mailto:)/i.test(u)) return { web: u };
  const s = /^#(local_[\w-]+)$/.exec(u); if (s) return { session: s[1]! };
  if (!u || u.startsWith('#') || u.startsWith('//') || (/^[a-z][\w+.-]*:/i.test(u) && !/^[^:/\\]+\.\w+(:\d+){1,2}$/.test(u))) return null;
  try { return { file: decodeURIComponent(u) }; } catch { return { file: u }; }
}
