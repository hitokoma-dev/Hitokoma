// The owner's answers from a page's buttons. A sealed page never sends one: it asks the
// hub's page, which checks the ask here against the data it delivered to that frame, shows
// the owner exactly what will be sent, and sends it only if they confirm. The hub checks
// again when it arrives.
import { inData } from "./links.js";

/** The longest item an answer can be about, in characters. */
export const MAX_ITEM = 200;

const ACTION = /^[a-z][a-z0-9_-]{0,39}$/;
// Characters that could make an item read differently from what it is: controls,
// invisible format characters (text direction, zero-width spaces and joiners, the
// byte-order mark), and line and paragraph separators.
const UNSAFE = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;

/**
 * Decides whether a page may ask the owner to send an answer: a short action name, and an
 * item, if any, that is plain text and a whole value in the data the hub delivered to that
 * frame. So a page can't make up what an answer is about.
 *
 * @param {unknown} action
 * @param {unknown} item
 * @param {unknown} data
 * @returns {{ ok: true, action: string, item?: string } | { ok: false, reason: string }}
 */
export function checkAnswer(action, item, data) {
  if (typeof action !== "string" || !ACTION.test(action)) {
    return {
      ok: false,
      reason: "An action is a short name such as acknowledge: lower-case letters, digits, - and _.",
    };
  }
  if (item === undefined || item === null) return { ok: true, action };
  if (typeof item !== "string" || item === "" || length(item) > MAX_ITEM || UNSAFE.test(item)) {
    return { ok: false, reason: `An item is plain text of at most ${MAX_ITEM} characters.` };
  }
  if (!inData(item, data)) {
    return {
      ok: false,
      reason: "An answer can only be about a value in the page's data, such as an incident's id.",
    };
  }
  return { ok: true, action, item };
}

/** How the chat and the dialog write an answer: "acknowledge · INC-2041". */
export function answerText(action, item) {
  return item ? `${action} · ${item}` : action;
}

/**
 * A text's length in characters (Unicode code points), as the hub counts it: "🙂" is one,
 * where String.length says two.
 * @param {string} text
 */
export function length(text) {
  let n = 0;
  for (const _ of text) n++;
  return n;
}
