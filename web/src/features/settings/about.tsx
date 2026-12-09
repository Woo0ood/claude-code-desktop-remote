import { useQuery } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { call } from '../../api/http';
import { drafts } from '../../domain/drafts';
import { language } from '../../domain/prefs';
import { useVersion } from '../../domain/version';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';
import { Icon, type IconName } from '../../ui/icon';
import { leave } from '../../ui/leave';
import { useBoot } from '../../shell';

const REPO = 'https://github.com/Woo0ood/claude-code-desktop-remote';

function Row({ label, value, mono }: { label: string; value: ReactNode; mono?: boolean }) {
  return <div className="ln about-row"><span className="grow">{label}</span><span className={mono ? 'val one mono' : 'val one'}>{value}</span></div>;
}

function Out({ href, icon, label, hint }: { href: string; icon: IconName; label: string; hint?: string }) {
  return <a className="ln" href={href} target="_blank" rel="noopener noreferrer">
    <span className="si-icon"><Icon name={icon} /></span>
    <span className="grow">{label}{hint && <small className="one">{hint}</small>}</span><Icon name="out" small /></a>;
}

/** What ccdr is, which copy is running here and on the computer, and where the project lives. */
export function About() {
  const t = useT(), boot = useBoot().data, { mine, next, known } = useVersion();
  // Asked only here: finding the version may start Claude Code once on the computer.
  const about = useQuery({ queryKey: ['about'], staleTime: 60000, queryFn: ({ signal }) => call<{ claude?: string }>('/api/about', { signal }) });
  const claude = about.isPending ? '…' : about.data?.claude ?? t('about.unknown');
  const state = next ? t('version.available') : known ? t('version.newest') : null;
  const backend = boot?.backend === 'cli' ? t('admin.backend.cli') : boot?.backend === 'desktop' ? t('admin.backend.desktop') : null;
  return <>
    <div className="about-hero">
      <img src="/icon.svg" width="64" height="64" alt="" />
      <h2>{t('app.name')}</h2>
      <p>{t('about.tagline')}</p>
      {state && <span className={next ? 'about-state new' : 'about-state'}>{state}</span>}
    </div>
    <section className="sg"><h3 className="gh">{t('version.title')}</h3><div className="gl">
      <Row label="ccdr" value={boot?.version ?? '—'} mono />
      <Row label={t('about.client')} value={mine ?? '—'} mono />
      {next && <div className="ln"><span className="grow">{t('about.newClient')}</span><Button small kind="primary" onClick={() => { drafts.flush(); leave.reload(); }}>{t('version.load')}</Button></div>}
    </div></section>
    <section className="sg"><h3 className="gh">{t('about.computer')}</h3><div className="gl">
      <Row label={t('about.host')} value={boot?.host ?? '—'} />
      {backend && <Row label={t('about.backend')} value={backend} />}
      <Row label={t('about.claude')} value={claude} mono={!!about.data?.claude} />
    </div></section>
    <section className="sg"><h3 className="gh">{t('about.links')}</h3><div className="gl">
      <Out href={REPO} icon="star" label="GitHub" hint={t('about.githubHint')} />
      <Out href={`${REPO}/blob/master/${language() === 'zh-CN' ? 'README.zh-CN.md' : 'README.md'}`} icon="file" label={t('about.guide')} hint={t('about.guideHint')} />
      <Out href={`${REPO}/releases`} icon="list" label={t('about.releases')} hint={t('about.releasesHint')} />
      <Out href={`${REPO}/issues/new`} icon="chat" label={t('about.issue')} hint={t('about.issueHint')} />
    </div></section>
  </>;
}
