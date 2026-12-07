import { useEffect, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { language, prefs } from '../domain/prefs';
import { useT } from '../i18n';
// Inlined: the admin page's CSP allows only data: images.
import icon from '../../public/icon.svg?inline';
import { keys, read, type Overview } from './api';
import { Ic, type IconName } from './ui';

export const pages = ['overview', 'devices', 'settings', 'logs'] as const;
export type Page = (typeof pages)[number];
const icons: Record<Page, IconName> = { overview: 'home', devices: 'phone', settings: 'sliders', logs: 'logs' };
const labels = { overview: 'admin.nav.overview', devices: 'admin.nav.devices', settings: 'admin.nav.settings', logs: 'admin.nav.logs' } as const;

const fromHash = (): Page => {
  const name = location.hash.replace(/^#\/?/, '');
  return (pages as readonly string[]).includes(name) ? (name as Page) : 'overview';
};

export function useRoute(): Page {
  const [page, setPage] = useState(fromHash);
  useEffect(() => {
    const sync = () => { setPage(fromHash()); scrollTo({ top: 0 }); };
    addEventListener('hashchange', sync);
    return () => removeEventListener('hashchange', sync);
  }, []);
  return page;
}

export const useOverview = () => useQuery({ queryKey: keys.overview, queryFn: read<Overview>('/overview'), refetchInterval: 4000 });

export function Shell({ page, children }: { page: Page; children: ReactNode }) {
  const t = useT();
  const locale = language();
  const overview = useOverview().data;
  const awaiting = overview?.sessions.awaiting ?? 0;
  const link = overview?.claude;
  const setLang = (lang: 'zh-CN' | 'en') => prefs.getState().set({ lang });

  return <div className="admin">
    <aside className="aside">
      <div className="brand"><img className="mark" src={icon} alt="" width={28} height={28} />
        <span><b>Desktop Remote</b><small>{t('admin.brandHint')}</small></span></div>
      <nav className="nav" aria-label={t('admin.nav.label')}>
        {pages.map(name => <a key={name} href={'#/' + name} className={page === name ? 'on' : undefined}
          aria-current={page === name ? 'page' : undefined}>
          <Ic name={icons[name]} />{t(labels[name])}
          {name === 'overview' && awaiting > 0 && <span className="n">{t('admin.nav.awaiting', { count: awaiting })}</span>}
        </a>)}
      </nav>
      <div className="spacer" />
      <div className="aside-foot">
        {link && <div className="row"><span className={'dot' + (link.connected ? '' : ' wait')} />
          {t(link.connected ? 'admin.link.on' : 'admin.link.off')}</div>}
        <div className="lang"><span>{t('look.lang')}</span>
          <span className="segmented" role="radiogroup" aria-label={t('look.lang')}>
            <button type="button" role="radio" aria-checked={locale === 'zh-CN'} className={locale === 'zh-CN' ? 'on' : undefined} onClick={() => setLang('zh-CN')}>中</button>
            <button type="button" role="radio" aria-checked={locale === 'en'} className={locale === 'en' ? 'on' : undefined} onClick={() => setLang('en')}>EN</button>
          </span></div>
      </div>
    </aside>
    <main className="main">{children}</main>
  </div>;
}
