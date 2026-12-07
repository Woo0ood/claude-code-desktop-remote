import { Link } from 'react-router';
import { installed, iPhone, offer } from '../../domain/install';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';

export function Install() {
  const t = useT(), now = offer(s => s.now);
  if (installed()) return <p>{t('install.done')}</p>;
  if (!window.isSecureContext) return <p>{t('install.https')}</p>;
  return (
    <>
      {now ? <><p>{t('install.why')}</p><div className="ac one1"><Button kind="primary" onClick={() => void now.prompt().then(() => offer.setState({ now: null }))}>{t('install.go')}</Button></div></>
        : iPhone() ? <><p>{t('install.why')}</p><ol className="stp"><li>{t('install.ios1')}</li><li>{t('install.ios2')}</li><li>{t('install.ios3')}</li></ol><p className="hint">{t('install.iosAgain')}</p><div className="ac one1"><Link className="bt" to="/settings/devices">{t('install.code')}</Link></div></>
          : <><p>{t('install.why')}</p><p>{t('install.menu')}</p></>}
    </>
  );
}
