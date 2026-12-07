/** How keyboard shortcuts are written: Mac and iPad use the system symbols, other systems use key names. */
export type KeyPlatform = 'apple' | 'windows' | 'other';

/** A shortcut. `primary` is ⌘ on Apple devices and Ctrl elsewhere; the app accepts either for those. */
export type Combo = { primary?: boolean; ctrl?: boolean; meta?: boolean; alt?: boolean; shift?: boolean; key: string };

export type KeyNames = { ctrl: string; alt: string; shift: string; win: string; super: string; enter: string };

export function keyPlatform(platform: string): KeyPlatform {
  if (/mac|iphone|ipad|ipod/i.test(platform)) return 'apple';
  if (/win/i.test(platform)) return 'windows';
  return 'other';
}

export function currentKeyPlatform(): KeyPlatform {
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  return keyPlatform(nav.userAgentData?.platform || nav.platform || '');
}

/** Mac order is ⌃⌥⇧⌘ with no separators (⌃⇧⌘J); elsewhere Ctrl, Alt, Shift, Win/Super joined by "+". */
export function formatKeys(c: Combo, platform: KeyPlatform, names: KeyNames): string {
  const ctrl = c.ctrl || (c.primary && platform !== 'apple');
  const meta = c.meta || (c.primary && platform === 'apple');
  if (platform === 'apple') {
    const key = c.key === 'Enter' ? '↩' : c.key;
    return (ctrl ? '⌃' : '') + (c.alt ? '⌥' : '') + (c.shift ? '⇧' : '') + (meta ? '⌘' : '') + key;
  }
  const key = c.key === 'Enter' ? names.enter : c.key;
  const parts = [ctrl && names.ctrl, c.alt && names.alt, c.shift && names.shift, meta && (platform === 'windows' ? names.win : names.super), key];
  return parts.filter(Boolean).join('+');
}
