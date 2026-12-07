import { DropdownMenu as M } from 'radix-ui';
import type { ReactNode } from 'react';
import { Icon, type IconName } from './icon';

/** A menu that grows out of its button, or out of the point that was clicked. */
export function Menu({ trigger, at, onOpen, onClose, restoreFocus, label, align = 'end', children }: { trigger?: ReactNode; at?: { x: number; y: number }; onOpen?: () => void; onClose?: () => void; restoreFocus?: () => boolean; label: string; align?: 'start' | 'end'; children: ReactNode }) {
  return (
    <M.Root {...(at ? { open: true } : {})} onOpenChange={o => { if (o) onOpen?.(); else onClose?.(); }}>
      <M.Trigger asChild>{at ? <span className="at0" style={{ left: at.x, top: at.y }} aria-hidden="true" /> : trigger}</M.Trigger>
      <M.Portal>
        <M.Content className="mn" aria-label={label} align={at ? 'start' : align} sideOffset={at ? 0 : 6} collisionPadding={10}
          onCloseAutoFocus={e => { if (at || document.activeElement?.matches('input, textarea') || restoreFocus?.()) e.preventDefault(); /* an item opened something to type in */ }}>{children}</M.Content>
      </M.Portal>
    </M.Root>
  );
}
export const MenuItem = ({ icon, danger, onPick, keep, current, disabled, children }: { icon?: IconName; danger?: boolean; onPick: () => void; keep?: boolean; current?: boolean; disabled?: boolean; children: ReactNode }) => (
  <M.Item aria-current={current || undefined} className={danger ? 'mi r' : 'mi'} disabled={disabled} onSelect={e => { if (keep) e.preventDefault(); onPick(); }}>{icon && <Icon name={icon} />}{children}</M.Item>
);
export function MenuSub({ label, children }: { label: string; children: ReactNode }) {
  return <M.Sub>
    <M.SubTrigger className="mi">{label}<span className="grow" /><Icon name="cv" small /></M.SubTrigger>
    <M.Portal><M.SubContent className="mn" aria-label={label} sideOffset={5} collisionPadding={10}>{children}</M.SubContent></M.Portal>
  </M.Sub>;
}
export const MenuLine = () => <M.Separator className="ml" />;
export const MenuPick = ({ value, names, onPick }: { value: string; names: string[]; onPick: (n: string) => void }) => (
  <M.RadioGroup value={value} onValueChange={onPick}>{names.map(n => <M.RadioItem key={n} className="mi" value={n}><span className="mk"><M.ItemIndicator><Icon name="ok" /></M.ItemIndicator></span>{n}</M.RadioItem>)}</M.RadioGroup>
);
