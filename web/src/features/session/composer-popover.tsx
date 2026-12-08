import { Popover } from 'radix-ui';
import { useEffect, useRef, type KeyboardEvent, type ReactNode, type ReactElement, type RefObject } from 'react';

type State = 'hover' | 'click' | null;

function moveRadioFocus(e: KeyboardEvent) {
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
  const step = e.key === 'ArrowDown' || e.key === 'ArrowRight' ? 1
    : e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? -1 : 0;
  if (!step || !(e.target instanceof HTMLButtonElement) || e.target.getAttribute('role') !== 'radio') return;
  const group = e.target.closest('[role=radiogroup]');
  if (!group) return;
  const choices = Array.from(group.querySelectorAll<HTMLButtonElement>('button[role=radio]:enabled'));
  const index = choices.indexOf(e.target);
  if (index < 0) return;
  e.preventDefault();
  choices[(choices.length + index + step) % choices.length]?.focus();
}

export function ComposerPopover({ label, trigger, state, onChange, hover, anchor, initialFocus, children }: {
  label: string;
  trigger: ReactElement;
  state: State;
  onChange: (state: State) => void;
  hover?: boolean;
  anchor?: RefObject<HTMLElement | null>;
  initialFocus?: RefObject<HTMLElement | null>;
  children: ReactNode;
}) {
  const content = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const restoreFocus = useRef(false);
  const pointerType = useRef('');
  const touchOpen = useRef(false);
  const closeTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const cancelClose = () => clearTimeout(closeTimer.current);
  useEffect(() => () => clearTimeout(closeTimer.current), [state]);
  const leave = () => {
    if (state !== 'hover') return;
    cancelClose();
    // Allow the pointer to cross the gap between the trigger and portaled content.
    closeTimer.current = setTimeout(() => onChange(null), 180);
  };
  return (
    <Popover.Root open={state !== null} onOpenChange={open => onChange(open ? 'click' : null)}>
      <Popover.Trigger asChild ref={button}
        onPointerEnter={e => {
          if (e.pointerType !== 'mouse' || !hover) return;
          cancelClose();
          if (!state) onChange('hover');
        }}
        onPointerLeave={leave}
        onPointerDown={e => { pointerType.current = e.pointerType; }}
        onClick={e => {
          touchOpen.current = e.detail !== 0 && pointerType.current === 'touch';
          pointerType.current = '';
          if (state !== 'hover') return;
          e.preventDefault();
          onChange('click');
          restoreFocus.current = true;
          content.current?.focus({ preventScroll: true });
        }}>
        {trigger}
      </Popover.Trigger>
      {anchor && <Popover.Anchor virtualRef={anchor} />}
      <Popover.Portal>
        <Popover.Content ref={content} className="composer-popover" aria-label={label} tabIndex={-1}
          side="top" align={anchor ? 'center' : 'end'} sideOffset={8} collisionPadding={8} avoidCollisions={!anchor}
          onOpenAutoFocus={e => {
            e.preventDefault();
            restoreFocus.current = state === 'click';
            if (restoreFocus.current) {
              const target = (!touchOpen.current && initialFocus?.current) || content.current;
              target?.focus({ preventScroll: true });
            }
          }}
          onCloseAutoFocus={e => {
            if (!restoreFocus.current || button.current?.closest('.cell:not([aria-current])')) e.preventDefault();
          }}
          onInteractOutside={e => {
            if (e.target instanceof Node && button.current?.contains(e.target)) e.preventDefault();
          }}
          onKeyDown={moveRadioFocus}
          onPointerEnter={cancelClose} onPointerLeave={leave}>
          {children}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
