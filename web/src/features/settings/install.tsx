import { Link } from 'react-router';
import { installed, iPhone, offer } from '../../domain/install';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';

/** One row: what installing gives and how, with the install button on the right when the browser offers one. */
export function Install() {
  const t = useT(), now = offer(s => s.now);
  if (installed()) return <div className="h"><div>{t('install.lead')}<small>{t('install.done')}</small></div><span className="state-tag">{t('install.installed')}</span></div>;
  if (!window.isSecureContext) return <div className="h"><div>{t('install.lead')}<small>{t('install.https')}</small></div></div>;
  if (now) return <div className="h"><div>{t('install.lead')}<small>{t('install.why')}</small></div>
    <Button small kind="primary" onClick={() => void now.prompt().then(() => offer.setState({ now: null }))}>{t('install.go')}</Button></div>;
  if (iPhone()) return <>
    <div className="h"><div>{t('install.lead')}<small>{t('install.why')}</small></div></div>
    <ol className="install-steps"><li>{t('install.ios1')}</li><li>{t('install.ios2')}</li><li>{t('install.ios3')}</li></ol>
    <p className="install-note">{t('install.iosAgain')} <Link to="/settings/devices">{t('install.code')}</Link></p>
  </>;
  return <div className="h"><div>{t('install.lead')}<small>{t('install.why')} {t('install.menu')}</small></div></div>;
}
