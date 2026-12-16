// What a page sends the hub's page, and what the hub tells it about answers: which were
// sent, and whether this reader may answer at all. No listeners on the page's own clicks
// here: those live in hitokoma.tsx, which every page imports first. Blocks import this
// module instead, so they never pull those in.
import { useSyncExternalStore } from "react";

/** Sends the hub's page a message. The frame has no origin of its own, so "*" is the only target. */
export function post(method: string, params?: unknown) {
  window.parent.postMessage({ jsonrpc: "2.0", method, params }, "*");
}

/**
 * Asks the hub to send the agent a reader's answer: an action, such as "acknowledge", and
 * the item it's about, a value from the page's data such as an incident's id. The hub
 * shows the reader exactly what will be sent and sends it only if they confirm.
 */
export function answer(action: string, item?: string) {
  post("ui/answer", item === undefined ? { action } : { action, item });
}

// The answers the hub says were sent, so a button can show it.
const sent = new Set<string>();
const listeners = new Set<() => void>();
const key = (action: unknown, item: unknown) => `${String(action)}\u0000${String(item ?? "")}`;

window.addEventListener("message", (event) => {
  if (event.source !== window.parent) return;
  const msg = event.data;
  if (msg?.jsonrpc !== "2.0" || msg.method !== "ui/answer-sent") return;
  sent.add(key(msg.params?.action, msg.params?.item));
  for (const l of listeners) l();
});

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Whether the reader sent this answer while the page has been open. */
export function useAnswerSent(action: string, item?: string): boolean {
  return useSyncExternalStore(subscribe, () => sent.has(key(action, item)));
}

// Whether the hub's latest ui/data message said this reader can only read the page.
let readOnly = false;

/** Called by hitokoma.tsx with each ui/data message; pages don't call it. */
export function setReadOnly(value: boolean) {
  if (value === readOnly) return;
  readOnly = value;
  for (const l of listeners) l();
}

/**
 * Whether this reader can only read the page: a visitor with its share link. Only the
 * owner can answer, and only what the owner does on the page is kept. A control of the
 * page's own that calls answer() is disabled with it.
 */
export function useReadOnly(): boolean {
  return useSyncExternalStore(subscribe, () => readOnly);
}

// What the page keeps for its owner (usePageState in hitokoma.tsx), one entry per key.
// The hub's page saves it; this frame sends nothing anywhere else.
type Kept = Record<string, unknown>;
let kept: Kept = {};
// Saves this frame asked for, and the latest the hub's page said it dealt with. While one
// is outstanding, state arriving from the hub is older than what's on screen.
let asked = 0;
let dealtWith = 0;
const keptListeners = new Set<() => void>();

function subscribeKept(listener: () => void) {
  keptListeners.add(listener);
  return () => keptListeners.delete(listener);
}

function showKept(next: Kept) {
  kept = next;
  for (const l of keptListeners) l();
}

function asKept(value: unknown): Kept {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Kept) : {};
}

/** Called by hitokoma.tsx with state the hub's page sent; pages don't call it. */
export function takeKept(value: unknown) {
  if (dealtWith < asked) return; // a change made here is on its way, and wins
  showKept(asKept(value));
}

window.addEventListener("message", (event) => {
  if (event.source !== window.parent) return;
  const msg = event.data;
  if (msg?.jsonrpc !== "2.0") return;
  if (msg.method === "ui/state") takeKept(msg.params?.state);
  if (msg.method === "ui/state-saved" && typeof msg.params?.n === "number") {
    dealtWith = Math.max(dealtWith, msg.params.n);
  }
});

// The value kept under key: only the object's own, so a key such as "constructor" starts
// empty like any other.
const own = (key: string) => (Object.hasOwn(kept, key) ? kept[key] : undefined);

/** The value kept under key, or undefined. */
export function useKept(key: string): unknown {
  return useSyncExternalStore(subscribeKept, () => own(key));
}

/** Keeps value under key: on screen at once, and saved by the hub's page for the owner. */
export function keep(key: string, value: unknown) {
  showKept({ ...kept, [key]: value });
  if (readOnly) return; // a visitor's change stays on their screen
  let json: string;
  try {
    json = JSON.stringify(kept);
  } catch (err) {
    console.error(`usePageState("${key}"): this value can't be kept, so it wasn't saved:`, err);
    return;
  }
  asked++;
  post("ui/save-state", { json, n: asked });
}

/** What's kept now, for a setter that's given a function of the old value. */
export function keptNow(key: string): unknown {
  return own(key);
}
