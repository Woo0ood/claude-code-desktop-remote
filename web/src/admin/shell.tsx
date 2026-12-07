import { useEffect, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { language, prefs } from '../domain/prefs';
import { useT } from '../i18n';
import { keys, read, type Overview } from './api';

export const pages = ['overview', 'devices', 'settings', 'logs'] as const;
export type Page = (typeof pages)[number];

const glyph: Record<Page, ReactNode> = {
  overview: <svg viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" /><circle cx="8" cy="8" r="2" /></svg>,
  devices: <svg viewBox="0 0 16 16"><rect x="4" y="1.5" width="8" height="13" rx="2" /><path d="M7 12h2" /></svg>,
  settings: <svg viewBox="0 0 16 16"><path d="M2 4h8M13 4h1M2 12h2M7 12h7" /><circle cx="11.5" cy="4" r="1.5" /><circle cx="5.5" cy="12" r="1.5" /></svg>,
  logs: <svg viewBox="0 0 16 16"><path d="M3 4h10M3 8h10M3 12h6" /></svg>,
};

const fromHash = (): Page => {
  const name = location.hash.replace(/^#\/?/, '');
  return (pages as readonly string[]).includes(name) ? (name as Page) : 'overview';
};

export function useRoute(): Page {
  const [page, setPage] = useState(fromHash);
  useEffect(() => {
    const sync = () => setPage(fromHash());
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
  const badge: Partial<Record<Page, ReactNode>> = {
    overview: overview && overview.sessions.awaiting > 0
      ? <em className="nav-badge warn">{t('admin.nav.awaiting', { count: overview.sessions.awaiting })}</em> : null,
    devices: overview ? <em className="nav-badge">{overview.devices.total}</em> : null,
  };
  const link = overview?.claude;

  return <div className="admin">
    <nav className="admin-nav" aria-label={t('admin.nav.label')}>
      <div className="admin-brand">
        <span className="admin-logo" aria-hidden="true">C</span>
        <span><b>{t('admin.brand')}</b><small>{t('admin.brandHint')}</small></span>
      </div>
      {pages.map(name => <a key={name} href={'#/' + name} className={page === name ? 'on' : undefined}
        aria-current={page === name ? 'page' : undefined}>
        <span className="nav-glyph" aria-hidden="true">{glyph[name]}</span>
        {t(`admin.nav.${name}`)}
        {badge[name]}
      </a>)}
      <div className="admin-nav-foot">
        {link && <span className="nav-link"><i className={'dot' + (link.connected ? '' : ' warn')} />
          {t(link.connected ? 'admin.link.on' : 'admin.link.off')}</span>}
        <select aria-label={t('look.lang')} value={locale} onChange={event =>
          prefs.getState().set({ lang: event.target.value === 'zh-CN' ? 'zh-CN' : 'en' })}>
          <option value="en">{t('lang.en')}</option>
          <option value="zh-CN">{t('lang.zh')}</option>
        </select>
      </div>
    </nav>
    <main className="admin-main">{children}</main>
  </div>;
}

export function PageHead({ title, hint, children }: { title: string; hint: string; children?: ReactNode }) {
  return <header className="page-head">
    <div><h1>{title}</h1><p>{hint}</p></div>
    {children}
  </header>;
}

export function Card({ title, aside, children, className }: { title?: string; aside?: ReactNode; children: ReactNode; className?: string }) {
  return <section className={'admin-card' + (className ? ' ' + className : '')}>
    {title && <h2>{title}{aside && <span className="card-aside">{aside}</span>}</h2>}
    {children}
  </section>;
}
