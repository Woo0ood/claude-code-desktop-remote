import type { Message } from '../api/types';

/** A side chat's fork copies the main chat's turns into its transcript; its own rows start at its creation time. */
export function ownSideChatMessages(messages: Message[], createdAt?: number): { messages: Message[]; cut: boolean } {
  if (!createdAt) return { messages, cut: false };
  const start = messages.findIndex(m => !!m.ts && Date.parse(m.ts) >= createdAt);
  if (start < 0) return { messages: messages.length ? [] : messages, cut: messages.length > 0 };
  return { messages: messages.slice(start), cut: start > 0 };
}
