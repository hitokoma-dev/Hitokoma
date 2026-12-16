import { describe, it } from "node:test";
import { merge, quoted, readThrough } from "../static/js/conversation.js";
import { expect } from "./expect.js";

const you = (id, text) => ({ id, from: "you", text, at: "2026-11-21T10:00:00Z" });
const agent = (id, replyTo, text) => ({
  id,
  from: "agent",
  reply_to: replyTo,
  text,
  at: "2026-11-21T10:00:05Z",
});

describe("the owner's chat", () => {
  it("adds each message once, in the order they were sent", () => {
    const start = [you(1, "one"), agent(2, 1, "first answer")];
    const merged = merge(start, [
      agent(4, 3, "second answer"),
      agent(2, 1, "first answer"),
      you(3, "two"),
    ]);
    expect(merged.map((m) => m.id)).toEqual([1, 2, 3, 4]);
    // Nothing new: the same list, so nothing is drawn again.
    expect(merge(start, [you(1, "one")])).toBe(start);
  });

  it("places a reply that got its id just before a message already shown", () => {
    // The chat has read through 10. A reply is stored as 11; the owner's send is stored as
    // 12, and its answer comes back first and is shown at once. The fetch that follows
    // still asks from 10 (the chat moves its cursor only with readThrough, on what a fetch
    // returned; the browser tests hold a send back to prove the chat does so), and what
    // it returns falls into place.
    const shown = merge([you(10, "first question")], [you(12, "second question")]);
    const fetched = [agent(11, 10, "the reply"), you(12, "second question")];
    expect(merge(shown, fetched).map((m) => m.id)).toEqual([10, 11, 12]);
    expect(readThrough(10, fetched)).toBe(12);
    expect(readThrough(12, [])).toBe(12);
    expect(readThrough(12, [agent(11, 10, "an older one")])).toBe(12);
  });

  it("quotes the question with a reply that doesn't follow it", () => {
    const messages = [
      you(1, "How many are open?"),
      you(2, "Which is oldest?"),
      agent(3, 2, "INC-2041."), // answers the message right before it
      agent(4, 1, "Two."), // answers one further back
      you(5, "Thanks"),
    ];
    expect(quoted(messages, 2)).toBe(null);
    expect(quoted(messages, 3)).toBe(messages[0]);
    expect(quoted(messages, 4)).toBe(null); // the owner's own messages quote nothing
    // A reply whose question isn't on screen quotes nothing, and doesn't fail.
    expect(quoted([agent(9, 8, "an old answer")], 0)).toBe(null);
  });
});
