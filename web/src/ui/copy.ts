/** Copies text. The clipboard API is missing on plain-HTTP pages, so there is the old way as well. */
export async function copyText(text: string): Promise<boolean> {
  try { if (navigator.clipboard) { await navigator.clipboard.writeText(text); return true; } } catch { /* refused: try the other way */ }
  const el = document.createElement('textarea'), back = document.activeElement as HTMLElement | null;
  el.value = text; el.readOnly = true; el.style.cssText = 'position:fixed;opacity:0;font-size:16px';
  document.body.append(el); el.select();
  try { return document.execCommand('copy'); } catch { return false; } finally { el.remove(); back?.focus?.(); }
}
