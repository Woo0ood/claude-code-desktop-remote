import type { ReactNode } from 'react';
import { Link, Navigate, useParams } from 'react-router';
import { drafts } from '../../domain/drafts';
import { prefs } from '../../domain/prefs';
import { useVersion } from '../../domain/version';
import { useT, type Key } from '../../i18n';
import { Button } from '../../ui/button';
import { Options } from '../../ui/controls';
import { Icon, type IconName } from '../../ui/icon';
import { leave } from '../../ui/leave';
import { SheetPage } from '../../ui/page';
import { useWide } from '../../ui/wide';
import { useBoot } from '../../shell';
import { shortcut } from '../../ui/shortcut';
import { Notify } from '../notify/notify';
import { splitKeys } from '../split/keys';
import { Devices } from './devices';
import { Install } from './install';

function Group({ title, children }: { title: string; children: ReactNode }) {
  return <section className="sg"><h3 className="gh">{title}</h3><div className="gl">{children}</div></section>;
}

/** What ccdr is running here, and a way to load a newer copy of the client when the computer has one. */
function About() {
  const t = useT(), boot = useBoot().data, { mine, next, known } = useVersion();
  const name = boot?.version ? t('version.ccdr', { v: boot.version }) : mine ? t('version.mine', { v: mine }) : t('app.name');
  const state = next ? t('version.available') : known ? t('version.newest') : '';
  return <div className="fd"><div className="h"><div>{t('version.title')}<small>{state ? `${name} · ${state}` : name}</small></div>
    {next && <Button small kind="primary" onClick={() => { drafts.flush(); leave.reload(); }}>{t('version.load')}</Button>}</div></div>;
}

function General() {
  const t = useT(), p = prefs();
  return <>
    <Group title={t('general.look')}>
      <div className="fd"><div className="h">{t('look.lang')}</div><Options label={t('look.lang')} value={p.lang} onPick={lang => p.set({ lang })} options={[{ id: 'auto', name: t('look.auto') }, { id: 'zh-CN', name: t('lang.zh') }, { id: 'en', name: t('lang.en') }]} /></div>
      <div className="fd"><div className="h">{t('look.theme')}</div><Options label={t('look.theme')} value={p.theme} onPick={theme => p.set({ theme })} options={[{ id: 'auto', name: t('look.auto') }, { id: 'light', name: t('look.light') }, { id: 'dark', name: t('look.dark') }]} /></div>
    </Group>
    <section className="sg"><h3 className="gh">{t('notify.title')}</h3><Notify /></section>
    <Group title={t('install.title')}><div className="fd install"><Install /></div></Group>
    <Group title={t('version.about')}><About /></Group>
  </>;
}

function keyLabel(code: string): string {
  if (code === 'BracketLeft') return '[';
  if (code === 'BracketRight') return ']';
  return code.replace(/^(?:Key|Digit)([A-Z0-9])$/, '$1');
}

function Shortcuts() {
  const t = useT();
  // Split view needs Ctrl and ⌘ (the Windows or Super key elsewhere) together; the others take ⌘ or Ctrl.
  const splitBindings = splitKeys.map(([command, binding]) => ({
    label: `shortcuts.${command}` as const,
    key: shortcut({ ctrl: true, meta: true, shift: binding.shiftKey, key: keyLabel(binding.code) }),
  }));
  const shortcuts: { label: Key; key: string }[] = [
    { label: 'shortcuts.search', key: shortcut({ primary: true, key: 'K' }) },
    { label: 'shortcuts.newTask', key: shortcut({ alt: true, key: 'N' }) },
    { label: 'shortcuts.send', key: shortcut({ primary: true, key: 'Enter' }) },
    { label: 'shortcuts.stop', key: shortcut({ primary: true, key: '.' }) },
    ...splitBindings,
  ];
  return <>
    <p className="hint">{t('shortcuts.physicalKeys')}</p>
    <dl className="gl">{shortcuts.map(({ label, key }) =>
      <div className="fd h" key={label}><dt>{t(label)}</dt><dd style={{ margin: 0 }}><kbd>{key}</kbd></dd></div>)}</dl>
  </>;
}

type Page = { id: string; icon: IconName; title: Key; hint: Key; body: () => ReactNode };
const PAGES: Page[] = [
  { id: 'general', icon: 'sun', title: 'general.title', hint: 'general.hint', body: () => <General /> },
  { id: 'devices', icon: 'phone', title: 'devices.title', hint: 'devices.hint', body: () => <Devices /> },
];
const SHORTCUTS: Page = { id: 'shortcuts', icon: 'ctl', title: 'shortcuts.title', hint: 'shortcuts.hint', body: () => <Shortcuts /> };
/** Addresses of pages that were merged or moved, so old links still land somewhere sensible. */
const MOVED: Record<string, string> = { notify: '/settings/general', look: '/settings/general', install: '/settings/general', usage: '/settings/general', schedule: '/schedule' };

export function Settings() {
  const t = useT(), wide = useWide(), asked = useParams().page;
  if (asked && MOVED[asked]) return <Navigate to={MOVED[asked]} replace />;
  const id = asked ?? (wide ? 'general' : '');
  const pages = wide ? [...PAGES, SHORTCUTS] : PAGES, page = pages.find(p => p.id === id);

  if (wide) return <SheetPage title={t('settings.title')}>
    <div className="sc settings-wide">
      <nav className="stabs" aria-label={t('settings.title')}>{pages.map(p =>
        <Link key={p.id} to={`/settings/${p.id}`} className={p.id === id ? 'on' : undefined} aria-current={p.id === id ? 'page' : undefined}>{t(p.title)}</Link>)}</nav>
      <div className="pg">{page?.body()}</div>
    </div>
  </SheetPage>;

  const nav = <nav className="sn" aria-label={t('settings.title')}>
    <div className="gl">{pages.map(p => <Link key={p.id} className="ln" to={`/settings/${p.id}`}>
      <span className="si-icon"><Icon name={p.icon} /></span>
      <span className="grow">{t(p.title)}<small className="one">{t(p.hint)}</small></span><Icon name="cv" small /></Link>)}</div>
  </nav>;
  return <SheetPage title={page ? t(page.title) : t('settings.title')} parent={page ? '/settings' : undefined}>
    <div key={id} className={page ? 'sc sub' : 'sc'}>{page ? <div className="pg">{page.body()}</div> : nav}</div>
  </SheetPage>;
}

