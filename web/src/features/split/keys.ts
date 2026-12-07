import { focusStep, focusTo, move, reopen, type Dir } from '../../domain/split';
import { closeCell, newBelow, newRight } from './commands';
import { isSplit, split } from '../../domain/split-store';
import { t } from '../../i18n';
import { toast } from '../../ui/toast';
import { actOnSplit } from './actions';

const chord = (code: string, shiftKey = false) => ({ code, ctrlKey: true, metaKey: true, altKey: false, shiftKey });

export const SPLIT_KEYS = {
  focusNext: chord('BracketRight'),
  focusPrev: chord('BracketLeft'),
  focusLeft: chord('KeyJ'),
  focusRight: chord('KeyL'),
  focusUp: chord('KeyI'),
  focusDown: chord('KeyM'),
  moveLeft: chord('KeyJ', true),
  moveRight: chord('KeyL', true),
  moveUp: chord('KeyI', true),
  moveDown: chord('KeyM', true),
  newRight: chord('KeyR'),
  newBelow: chord('KeyB'),
  closeCell: chord('KeyX'),
  reopen: chord('KeyU'),
} as const;

type SplitKey = keyof typeof SPLIT_KEYS;
export const splitKeys = Object.entries(SPLIT_KEYS) as [SplitKey, ReturnType<typeof chord>][];

export function splitKey(e: KeyboardEvent): keyof typeof SPLIT_KEYS | null {
  if (!e.ctrlKey || !e.metaKey || e.altKey || e.isComposing || e.keyCode === 229) return null;
  return splitKeys.find(([, key]) => key.code === e.code && key.shiftKey === e.shiftKey)?.[0] ?? null;
}

const moveFocused = (dir: Dir) => (current: string | null) => actOnSplit(current, l => move(l, l.focus, dir));
const stepFocus = (step: 1 | -1) => (current: string | null) => actOnSplit(current, l => focusStep(l, step));
const focusDirection = (dir: Dir) => (current: string | null) => actOnSplit(current, l => focusTo(l, dir));

const actions = {
  focusNext: stepFocus(1),
  focusPrev: stepFocus(-1),
  focusLeft: focusDirection('left'),
  focusRight: focusDirection('right'),
  focusUp: focusDirection('up'),
  focusDown: focusDirection('down'),
  moveLeft: moveFocused('left'),
  moveRight: moveFocused('right'),
  moveUp: moveFocused('up'),
  moveDown: moveFocused('down'),
  newRight,
  newBelow,
  closeCell: (_current, focused) => { if (focused !== undefined) closeCell(focused); },
  reopen: current => {
    if (!actOnSplit(current, reopen)) toast.show({ text: t('split.full') });
  },
} satisfies Record<SplitKey, (current: string | null, focused: string | undefined) => void>;

export function dispatchSplitKey(command: SplitKey, e: KeyboardEvent, current: string | null): void {
  if (e.defaultPrevented) return;
  const dialog = '[role="dialog"]';
  if (e.target instanceof Element && e.target.closest(dialog)) return;
  if (document.querySelector(`${dialog}:not([data-state="closed"]):not([hidden]):not([aria-hidden="true"])`)) return;
  const { layout } = split.getState();
  const opening = command === 'newRight' || command === 'newBelow';
  if (!layout && !(opening && current)) return;
  if (command === 'reopen' && !layout?.closed) return;
  if (!opening && command !== 'reopen' && !isSplit(layout)) return;
  e.preventDefault();
  if (e.repeat) return;
  actions[command](current, layout?.focus);
}
