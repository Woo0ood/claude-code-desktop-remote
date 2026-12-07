import type { Message, NextBox } from '../api/types';

const TURN_TOOL = /(^|__)ccd_turn__(wrap_up|update_plan)$/;
/** Tools that only draw something in the desktop app: not a step of the work. */
export const isTurnTool = (name: string): boolean => TURN_TOOL.test(name);

/** The question the last turn ended with, while nothing has been said since. */
export function nextBox(messages: Message[]): (NextBox & { id: string }) | null {
  const refused = new Set<string>();
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i]!;
    if (m.role === 'user' || m.role === 'peer') return null;
    if (m.role === 'result' && m.error) m.forTools?.forEach(id => refused.add(id));
    const tool = m.tools?.findLast(t => t.box && !refused.has(t.id ?? ''));
    if (tool?.box) return tool.box.ask ? { id: tool.id ?? '', ...tool.box } : null;
  }
  return null;
}

// Buttons of the app rather than answers. Pressing one there sends a sentence like these; one that is about the app's
// own window (archive, a new session) has no meaning from here.
const APP: Record<string, string> = {
  commit: 'Commit the working tree changes with a sensible message.', create_pr: 'Push this branch and open a pull request.', merge: 'Merge the pull request.', fix_ci: 'Fix the failing CI checks.',
  address_comments: 'Address the review comments on the pull request.', resolve_conflicts: 'Resolve the merge conflicts.', verify: 'Verify that the change works.',
};
/** What a button sends as your message; null when it does nothing here. */
export const says = (a: NextBox['actions'][number]): string | null => (a.action ? (a.action in APP ? a.label || APP[a.action]! : null) : a.label || null);
