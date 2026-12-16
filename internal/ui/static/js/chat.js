// The owner's chat beside a page: what they send the agent that made it, and its replies.
import { answerText, length } from "./answers.js";
import { merge, quoted, readThrough } from "./conversation.js";
import { el } from "./dom.js";
import { formatTime, marks } from "./format.js";

/** The longest message, in characters; the hub's limit. */
export const MAX_MESSAGE = 4000;
/** How often the chat asks the hub for news: while it's open, and while it's closed. */
const ASK_OPEN_MS = 3_000;
const ASK_CLOSED_MS = 15_000;

/**
 * Makes the chat for the page named name, in panel, opened and closed by toggle.
 *
 * The chat asks the hub for news by itself, every few seconds: nothing about it travels
 * on the page's event stream. Everything it sends and fetches names the page's hidden id,
 * so when the name passes to another page the chat starts empty, and nothing meant for
 * the old page reaches the new one.
 *
 * @param {{ name: string, agent: string, panel: HTMLElement, toggle: HTMLButtonElement }} o
 */
export function createChat({ name, agent, panel, toggle }) {
  /** @type {string | null} The hidden id of the page on screen. */
  let pageId = null;
  /** @type {import("./conversation.js").Message[]} */
  let messages = [];
  let cursor = 0;
  let state = { answers: "never", answering: false, waiting: 0 };
  let unread = 0;
  /** Whether the conversation has been fetched once: what was there then isn't news. */
  let loaded = false;
  let asking = false;
  let timer = 0;
  /** @type {{ text: string, key: string } | null} The send that failed, to try again as itself. */
  let failed = null;

  const list = el("ol", { class: "chat-list" });
  const stands = el("p", { class: "chat-stands" });
  const status = el("p", { class: "chat-status", role: "status" });
  const problem = el("p", { class: "dialog-error", role: "alert", hidden: true });
  const box = el("textarea", {
    class: "field chat-box",
    rows: "2",
    "aria-label": `Message to ${agent}`,
    placeholder: `Ask ${agent} about this page, or for a change to it`,
  });
  const send = el("button", { class: "key key-main", type: "submit", text: "Send" });
  const form = el("form", { class: "chat-form" }, box, send);
  panel.append(
    el(
      "div",
      { class: "chat-head" },
      el("div", {}, el("h2", { text: agent }), stands),
      el("button", {
        class: "link",
        type: "button",
        text: "Close",
        onclick: () => open(false),
      }),
    ),
    list,
    status,
    problem,
    form,
  );

  const isOpen = () => !panel.hidden;

  const draw = () => {
    const atEnd = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
    list.replaceChildren(
      ...messages.map((m, i) => {
        const question = quoted(messages, i);
        return el(
          "li",
          { class: m.from === "you" ? "chat-you" : "chat-agent", title: formatTime(m.at) },
          question &&
            el("p", {
              class: "chat-quote",
              text: question.action ? answerText(question.action, question.item) : question.text,
            }),
          m.action
            ? el("p", { class: "chat-answer", text: answerText(m.action, m.item) })
            : m.from === "you"
              ? el("p", { text: m.text })
              : el(
                  "p",
                  {},
                  ...marks(m.text).map((t) =>
                    t.kind === "text" ? t.text : el(t.kind, { text: t.text }),
                  ),
                ),
        );
      }),
    );
    if (!messages.length) {
      list.append(
        el(
          "li",
          { class: "chat-empty" },
          state.answers === "never"
            ? `Nothing collects this page's messages yet. ${agent} answers here once its code asks for them:`
            : `What you write here goes to ${agent}, and its answers come back here.`,
          state.answers === "never" &&
            el("code", {
              class: "code cut",
              text: `for msg in hub.page("${name}").listen():\n    msg.reply(...)`,
            }),
          state.answers === "never" &&
            el("span", {
              text: "An assistant does the same with the wait_for_messages tool. You can write now; it's answered then.",
            }),
        ),
      );
    }
    if (atEnd) list.scrollTop = list.scrollHeight;
    stands.textContent = {
      now: "Online: an agent is listening",
      before: "Answers questions when it next runs",
      never: "No agent answers questions here yet",
    }[state.answers];
    status.textContent = state.answering
      ? `${agent} is answering…`
      : state.waiting === 0
        ? ""
        : state.answers === "now"
          ? `Waiting for ${agent}…`
          : state.answers === "before"
            ? `Sent. ${agent} answers when it next runs.`
            : "Sent. It's answered once the agent's code collects this page's messages.";
    toggle.textContent = unread ? `Ask ${agent} · ${unread} new` : `Ask ${agent}`;
  };

  /** Fetches what's new. One fetch at a time, and never for a tab nobody is looking at. */
  const ask = async () => {
    if (!pageId || asking || document.hidden) return;
    asking = true;
    const id = pageId;
    try {
      const res = await fetch(`/p/${name}/messages?id=${encodeURIComponent(id)}&after=${cursor}`, {
        headers: { Accept: "application/json" },
      });
      // The page changed under the chat, or the owner signed out: the page's own look at
      // the hub sorts that out, and tells the chat which page it's on.
      if (!res.ok || id !== pageId) return;
      const news = await res.json();
      if (news.page_id !== pageId) return;
      // New replies are told by their ids, not by where they land: one can sort in before a
      // message already shown.
      const had = new Set(messages.map((m) => m.id));
      const replies = news.messages.filter((m) => m.from === "agent" && !had.has(m.id));
      messages = merge(messages, news.messages);
      cursor = readThrough(cursor, news.messages);
      state = { answers: news.answers, answering: news.answering, waiting: news.waiting };
      if (loaded && !isOpen()) unread += replies.length;
      loaded = true;
      draw();
    } catch {
      // The hub can't be reached: the page's bar says so, and the next ask tries again.
    } finally {
      asking = false;
    }
  };

  const schedule = () => {
    clearInterval(timer);
    timer = pageId ? setInterval(ask, isOpen() ? ASK_OPEN_MS : ASK_CLOSED_MS) : 0;
  };

  const open = (on) => {
    panel.hidden = !on;
    toggle.setAttribute("aria-expanded", String(on));
    if (on) {
      unread = 0;
      draw();
      list.scrollTop = list.scrollHeight;
      box.focus();
      ask();
    } else {
      toggle.focus();
    }
    schedule();
  };
  toggle.addEventListener("click", () => open(!isOpen()));
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) ask();
  });

  /**
   * Posts a message for the page with the hidden id given: the one the sender was looking
   * at. Returns the stored message, or throws with the hub's words.
   */
  const post = async (id, body) => {
    let res;
    try {
      res = await fetch(`/p/${name}/messages`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id, ...body }),
      });
    } catch {
      throw new Error("Can't reach the hub. Try again.");
    }
    const answer = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(answer.error ?? `The hub answered ${res.status}.`);
    // An answer cut off on the way: the message may be stored or not. Sending again with
    // the same key settles it either way.
    if (typeof answer.id !== "number") {
      throw new Error("The hub's answer was cut off. Send again: it's stored once.");
    }
    if (id === pageId) {
      // Shown at once. The read cursor stays where it is: see readThrough.
      messages = merge(messages, [answer]);
      state = { ...state, waiting: state.waiting + 1 };
      draw();
      list.scrollTop = list.scrollHeight;
      ask();
    }
    return answer;
  };

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    const text = box.value.trim();
    if (!text || !pageId || send.disabled) return;
    problem.hidden = true;
    if (length(text) > MAX_MESSAGE) {
      problem.textContent = `That's over ${MAX_MESSAGE} characters. Shorten it and send again.`;
      problem.hidden = false;
      return;
    }
    // A send tried again is the same send: the hub stores it once.
    const key = failed?.text === text ? failed.key : `m-${crypto.randomUUID()}`;
    send.disabled = true;
    try {
      await post(pageId, { key, text });
      failed = null;
      // What was typed while it was on its way stays in the box.
      box.value = box.value.trim() === text ? "" : box.value;
    } catch (err) {
      failed = { text, key };
      problem.textContent = err.message;
      problem.hidden = false;
    }
    send.disabled = false;
  });
  // Enter sends, Shift+Enter makes a line, and Enter while composing (an IME) is the IME's.
  box.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      form.requestSubmit();
    }
  });

  draw();
  return {
    /**
     * Tells the chat which page is on screen, by its hidden id; null when there's none.
     * Another id is another conversation.
     * @param {string | null} id
     */
    setPage(id) {
      if (id === pageId) return;
      pageId = id;
      messages = [];
      cursor = 0;
      unread = 0;
      loaded = false;
      failed = null;
      state = { answers: "never", answering: false, waiting: 0 };
      draw();
      schedule();
      ask();
    },
    /**
     * Sends a button's answer the owner confirmed, for the page they confirmed it on.
     * @param {string} id @param {string} key @param {string} action @param {string} [item]
     */
    answer: (id, key, action, item) => post(id, { key, action, item }),
  };
}
