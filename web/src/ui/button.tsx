import type { ComponentPropsWithRef, ReactNode } from 'react';
import { Icon, type IconName } from './icon';

type Base = Omit<ComponentPropsWithRef<'button'>, 'className'>;

export function Button({ kind = 'plain', busy, small, children, disabled, type = 'button', ...rest }: Base & { kind?: 'primary' | 'plain' | 'danger'; busy?: boolean; small?: boolean; children: ReactNode }) {
  const cls = ['bt', kind === 'primary' && 'p', kind === 'danger' && 'd1', small && 'sm'].filter(Boolean).join(' ');
  return <button {...rest} type={type} className={cls} disabled={disabled || busy} aria-busy={busy || undefined}>{children}</button>;
}

/** A round button that is only an icon; `label` is what it is called. */
export function IconButton({ icon, label, on, ...rest }: Base & { icon: IconName; label: string; on?: boolean }) {
  return <button type="button" {...rest} className={on ? 'ib on' : 'ib'} aria-label={label} title={label} aria-pressed={on}><Icon name={icon} /></button>;
}
