// A page's conversation, as the owner's chat keeps it.

/**
 * @typedef {{ id: number, from: "you" | "agent", text: string, action?: string, item?: string,
 *   reply_to?: number, at: string }} Message
 */

/**
 * Adds messages to a conversation, once each and in the order they were sent.
 * @param {Message[]} messages
 * @param {Message[]} incoming
 * @returns {Message[]}
 */
export function merge(messages, incoming) {
  const seen = new Set(messages.map((m) => m.id));
  const added = incoming.filter((m) => !seen.has(m.id));
  return added.length ? [...messages, ...added].sort((a, b) => a.id - b.id) : messages;
}

/**
 * The last id a fetch has read through. Only a fetch, which answers in order, moves it: a
 * message the owner just sent is shown at once, but a reply could have taken the id just
 * before it and not been fetched yet, and reading on from the sent message's id would
 * skip that reply for good.
 *
 * @param {number} cursor
 * @param {Message[]} fetched
 */
export function readThrough(cursor, fetched) {
  return fetched.reduce((max, m) => Math.max(max, m.id), cursor);
}

/**
 * The question to show with a reply: the message it answers, when that isn't the owner's
 * message right before it. Replies come in the order agents send them, which needn't be
 * the order of the questions.
 *
 * @param {Message[]} messages
 * @param {number} index of the reply
 * @returns {Message | null}
 */
export function quoted(messages, index) {
  const reply = messages[index];
  if (reply.from !== "agent" || !reply.reply_to) return null;
  for (let i = index - 1; i >= 0; i--) {
    if (messages[i].from !== "you") continue;
    if (messages[i].id === reply.reply_to) return null; // it follows its question
    break;
  }
  return messages.find((m) => m.id === reply.reply_to) ?? null;
}
