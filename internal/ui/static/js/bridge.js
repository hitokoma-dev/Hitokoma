// The hub's side of the sealed frame. The frame says "ui/ready"; the hub answers with the
// data to render. The frame may also ask to open a link ("ui/open-link") or to send the
// agent an answer ("ui/answer"), which the hub checks against the data it delivered, and
// to save what the page keeps for its owner ("ui/save-state"). Nothing the frame sends is
// trusted, and what it keeps never counts as data the agent sent.

/**
 * What goes into the sealed frame: the data, or why there's none, and the first time what
 * the page keeps (state). Never freshness.
 * @typedef {{ data?: unknown, waiting?: boolean, reason?: string, readOnly?: boolean, state?: unknown }} Delivery
 */

/**
 * Listens for the frame's messages: answers "ui/ready" with the data, and hands
 * "ui/open-link" and "ui/answer" requests on, each with the data this page delivered to
 * that frame, to check it against. Call before the frame starts loading.
 *
 * load may answer nothing (undefined) when the frame is about to be replaced.
 *
 * @param {HTMLIFrameElement} frame
 * @param {() => Promise<Delivery | undefined>} load
 * @param {{
 *   onLink?: (req: { url: unknown, delivered: unknown }) => void,
 *   onAnswer?: (req: { action: unknown, item: unknown, delivered: unknown }) => void,
 *   onSaveState?: (req: { json: unknown, n: unknown }) => void,
 *   onStale?: () => void,
 * }} [handlers]
 */
export function connectFrame(frame, load, handlers = {}) {
  // Only data this listener sent counts: a reloaded frame starts with nothing.
  let delivered;
  let stopped = false;
  // The frame has no origin of its own, so "*" is the only target that works. That's safe
  // only while the frame can't navigate away, which the hub's frame-src enforces.
  const send = (method, params) =>
    frame.contentWindow?.postMessage({ jsonrpc: "2.0", method, params }, "*");
  const deliver = (delivery) => {
    delivered = delivery.data;
    send("ui/data", delivery);
  };
  const onMessage = async (event) => {
    if (event.source !== frame.contentWindow) return;
    const msg = event.data;
    if (msg?.jsonrpc !== "2.0") return;
    if (msg.method === "ui/open-link") {
      handlers.onLink?.({ url: msg.params?.url, delivered });
      return;
    }
    if (msg.method === "ui/answer") {
      handlers.onAnswer?.({ action: msg.params?.action, item: msg.params?.item, delivered });
      return;
    }
    if (msg.method === "ui/save-state") {
      handlers.onSaveState?.({ json: msg.params?.json, n: msg.params?.n });
      return;
    }
    // The hub served this frame a notice in place of the page: the address named a layout
    // that has since changed.
    if (msg.method === "ui/stale") {
      handlers.onStale?.();
      return;
    }
    if (msg.method !== "ui/ready") return;
    const delivery = await load();
    if (delivery && !stopped) deliver(delivery);
  };
  window.addEventListener("message", onMessage);
  return {
    /** Stops listening; the old frame's requests are ignored after this. */
    stop: () => {
      stopped = true;
      window.removeEventListener("message", onMessage);
    },
    /** Sends the frame new data without reloading it; later checks use this data. */
    deliver,
    /** Tells the frame an answer was sent, so its button can say so. */
    answered: (action, item) => send("ui/answer-sent", { action, item }),
    /** Hands the frame what the page keeps now, saved from another tab. */
    state: (state) => send("ui/state", { state }),
    /** Tells the frame its save numbered n was dealt with, kept or not. */
    stateSaved: (n) => send("ui/state-saved", { n }),
  };
}
