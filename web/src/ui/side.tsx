import { panel } from '../domain/panel';
import { useT } from '../i18n';
import { IconButton } from './button';

/** Brings the list back on a desktop, once it has been put away. */
export function SideButton() {
  const t = useT(), { side, setSide } = panel();
  return side ? null : <IconButton icon="list" label={t('side.show')} onClick={() => setSide(true)} />;
}
