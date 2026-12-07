import type { ReactNode } from 'react';
import { Link, useParams } from 'react-router';
import { prefs } from '../../domain/prefs';
import { useT, type Key } from '../../i18n';
import { Options, Switch } from '../../ui/controls';
import { Icon, type IconName } from '../../ui/icon';
import { SheetPage } from '../../ui/page';
import { useWide } from '../../ui/wide';
import { drafts } from '../../domain/drafts';
import { installed } from '../../domain/install';
import { useVersion } from '../../domain/version';
import { Button } from '../../ui/button';
import { leave } from '../../ui/leave';
import { Notify } from '../notify/notify';
import { SchedulePage } from '../schedule/schedule';
import { splitKeys } from '../split/keys';
import { Devices } from './devices';
import { Install } from './install';
import { UsagePage } from '../usage/usage';

function Look() {
  const t = useT(), p = prefs();
  return (
    <>
      <div className="fd"><div className="h">{t('look.lang')}</div><Options label={t('look.lang')} value={p.lang} onPick={lang => p.set({ lang })} options={[{ id: 'auto', name: t('look.auto') }, { id: 'zh-CN', name: t('lang.zh') }, { id: 'en', name: t('lang.en') }]} /></div>
      <div className="fd"><div className="h">{t('look.theme')}</div><Options label={t('look.theme')} value={p.theme} onPick={theme => p.set({ theme })} options={[{ id: 'auto', name: t('look.auto') }, { id: 'light', name: t('look.light') }, { id: 'dark', name: t('look.dark') }]} /></div>
      <div className="fd"><div className="h">{t('look.size')}</div><Options label={t('look.size')} value={p.size} onPick={size => p.set({ size })} options={[{ id: 's', name: t('look.small') }, { id: 'm', name: t('look.normal') }, { id: 'l', name: t('look.large') }]} /></div>
      <div className="fd"><div className="h"><div>{t('look.dense')}<small>{t('look.denseHint')}</small></div><Switch label={t('look.dense')} on={p.dense} onChange={dense => p.set({ dense })} /></div></div>
      <p className="hint">{t('look.note')}</p>
    </>
  );
}
function Version() {
  const t = useT(), { mine, next, known } = useVersion();
  if (!mine) return null;
  return <div className="ver">{next ? <Button onClick={() => { drafts.flush(); leave.reload(); }}>{t('version.load')}</Button> : known && <span>{t('version.newest')}</span>}<span className="mono">{t('version.mine', { v: mine })}</span></div>;
}

function keyLabel(code: string): string {
  if (code === 'BracketLeft') return '[';
  if (code === 'BracketRight') return ']';
  return code.replace(/^(?:Key|Digit)([A-Z0-9])$/, '$1');
}

function Shortcuts() {
  const t = useT(), cmd = t('shortcuts.cmd'), alt = t('shortcuts.alt');
  const splitBindings = splitKeys.map(([command, binding]) => {
    const modifiers = [t('shortcuts.ctrl'), cmd];
    if (binding.shiftKey) modifiers.push(t('shortcuts.shift'));
    return { label: `shortcuts.${command}` as const, key: [...modifiers, keyLabel(binding.code)].join('+') };
  });
  const shortcuts: { label: Key; key: string }[] = [
    { label: 'shortcuts.search', key: cmd + '+K' },
    { label: 'shortcuts.newTask', key: alt + '+N' },
    { label: 'shortcuts.send', key: cmd + '+' + t('shortcuts.enter') },
    { label: 'shortcuts.stop', key: cmd + '+.' },
    ...splitBindings,
  ];
  return <>
    <p className="hint">{t('shortcuts.physicalKeys')}</p>
    <dl className="gl">{shortcuts.map(({ label, key }) =>
      <div className="fd h" key={label}><dt>{t(label)}</dt><dd style={{ margin: 0 }}><kbd>{key}</kbd></dd></div>)}</dl>
  </>;
}

const PAGES: { id: string; icon: IconName; title: Key; hint: Key; body: () => ReactNode }[] = [
  { id: 'look', icon: 'sun', title: 'look.title', hint: 'look.hint', body: () => <Look /> },
  { id: 'devices', icon: 'phone', title: 'devices.title', hint: 'devices.hint', body: () => <Devices /> },
  { id: 'notify', icon: 'bell', title: 'notify.title', hint: 'notify.hint', body: () => <Notify /> },
  { id: 'usage', icon: 'clock', title: 'usage.title', hint: 'usage.hint', body: () => <UsagePage /> },
  { id: 'schedule', icon: 'clock', title: 'schedule.title', hint: 'schedule.hint', body: () => <SchedulePage /> },
  { id: 'install', icon: 'dw', title: 'install.title', hint: 'install.hint', body: () => <Install /> },
];
const shortcutsPage = { id: 'shortcuts', icon: 'ctl', title: 'shortcuts.title', hint: 'shortcuts.hint', body: () => <Shortcuts /> } as const;
export function Settings() {
  const t = useT(), wide = useWide(), id = useParams().page ?? (wide ? 'look' : '');
  const pages = wide ? [...PAGES, shortcutsPage] : PAGES, page = pages.find(p => p.id === id);
  const nav = (
    <nav className="sn" aria-label={t('settings.title')}>
      <div className="gl">{pages.filter(p => p.id !== 'install' || !installed()).map(p => <Link key={p.id} className={p.id === id ? 'ln on' : 'ln'} to={`/settings/${p.id}`} aria-current={p.id === id ? 'page' : undefined}><span className={`sqi ${p.id}`}><Icon name={p.icon} /></span><span className="grow">{t(p.title)}<small className="one">{t(p.hint)}</small></span><Icon name="cv" small /></Link>)}</div>
      <Version />
    </nav>
  );
  if (wide) return <SheetPage title={t('settings.title')}><div className="set">{nav}<div className="sc"><div className="pg"><h2>{page ? t(page.title) : ''}</h2>{page?.body()}</div></div></div></SheetPage>;
  return <SheetPage title={page ? t(page.title) : t('settings.title')} parent={page ? '/settings' : undefined}><div key={id} className={page ? 'sc sub' : 'sc'}>{page ? <div className="pg">{page.body()}</div> : nav}</div></SheetPage>;
}
