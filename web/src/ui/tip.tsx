import { Tooltip } from 'radix-ui';
import type { ReactElement, ReactNode } from 'react';
import './tip.css';

/** Wraps an app's root: tips appear after a short pause, and moving on to the next control shows its tip at once. */
export const TipProvider = ({ children }: { children: ReactNode }) =>
  <Tooltip.Provider delayDuration={300} skipDelayDuration={400}>{children}</Tooltip.Provider>;

/** A short label shown beside a control on hover or keyboard focus; touch screens never show it. `child` must take a ref. */
export function Tip({ label, children }: { label: ReactNode; children: ReactElement }) {
  return <Tooltip.Root>
    <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
    <Tooltip.Portal>
      <Tooltip.Content className="tip" side="top" sideOffset={6} collisionPadding={8}>{label}</Tooltip.Content>
    </Tooltip.Portal>
  </Tooltip.Root>;
}
