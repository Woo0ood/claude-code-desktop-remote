import { currentKeyPlatform, formatKeys, type Combo } from '../domain/keys';
import { t } from '../i18n';

/** A shortcut written the way this device's keyboard shows it. */
export const shortcut = (combo: Combo): string => formatKeys(combo, currentKeyPlatform(), {
  ctrl: t('shortcuts.ctrl'), alt: t('shortcuts.alt'), shift: t('shortcuts.shift'),
  win: t('shortcuts.win'), super: t('shortcuts.super'), enter: t('shortcuts.enter'),
});
