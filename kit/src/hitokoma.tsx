// The "hitokoma" module pages import. It runs inside the sealed frame, so the hub treats
// everything it sends as untrusted.
import {
  Component,
  type ComponentType,
  type ErrorInfo,
  type ReactNode,
  useCallback,
  useRef,
  useSyncExternalStore,
} from "react";
import { createRoot } from "react-dom/client";
import ReactMarkdown from "react-markdown";
import { keep, keptNow, post, setReadOnly, takeKept, useKept } from "./post";

export { answer, useReadOnly } from "./post";

// WebRTC can send packets the frame's CSP doesn't cover, so remove it. This runs before
// any page code: every page imports this module through the hub's wrapper, and imports
// run first. Page code can't shadow globalThis in this module's scope, and a page that
// replays itself in a nested srcdoc frame loads this module again there.
for (const k of [
  "RTCPeerConnection",
  "webkitRTCPeerConnection",
  "RTCDataChannel",
  "RTCSessionDescription",
  "RTCIceCandidate",
]) {
  try {
    delete (globalThis as Record<string, unknown>)[k];
  } catch {
    // not deletable here; the CSP and sandbox still apply
  }
}

// reason "new_layout": an edit changed the data shape and the old data was cleared.
type Delivery = { data: unknown; waiting: boolean; reason?: string };

let current: Delivery | undefined;
let mounted = false;
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function snapshot() {
  return current;
}

window.addEventListener("message", (event) => {
  if (event.source !== window.parent) return;
  const msg = event.data;
  if (msg?.jsonrpc !== "2.0" || msg.method !== "ui/data") return;
  current = {
    data: msg.params?.data,
    waiting: msg.params?.waiting === true,
    reason: msg.params?.reason === "new_layout" ? "new_layout" : undefined,
  };
  setReadOnly(msg.params?.readOnly === true); // kept in post.ts, where the blocks read it
  // The first delivery carries what the page keeps; later ones leave it to ui/state.
  if (msg.params && "state" in msg.params) takeKept(msg.params.state);
  for (const l of listeners) l();
});

// Links never navigate the sealed frame. A click on an ordinary link asks the hub instead,
// which opens it only if the address is one the agent sent in the page's data, and only
// after the reader confirms. Links within the page (#section) still work.
function askToOpen(event: MouseEvent) {
  const link = (event.target as Element | null)?.closest?.("a[href]");
  const href = link?.getAttribute("href");
  if (!href || href.startsWith("#")) return;
  event.preventDefault();
  post("ui/open-link", { url: href });
}
document.addEventListener("click", askToOpen, true);
document.addEventListener("auxclick", askToOpen, true);

// An error before the page mounts (for example in its top-level code) would otherwise
// leave a blank frame.
window.addEventListener("error", (event) => {
  if (!mounted) showFailureWithoutReact(event.message);
});

/** The data the agent sent for this page. It's always there when the page renders. */
export function usePageData<T = unknown>(): T {
  return useSyncExternalStore(subscribe, snapshot)?.data as T;
}

/**
 * State the page keeps for its owner: like React's useState, but kept by Hitokoma, so it
 * survives a reload and shows in the owner's other tabs. For what the owner does on the
 * page: the ticks on a list, the items added to it, a game's guesses; never personal
 * details. The page keeps one object, an entry per key, up to 32 KB of JSON; if two tabs
 * change it in the same moment, the later save wins. Anyone the page is shared with sees it
 * only if the owner chose that when sharing; otherwise it starts for them from initial. A
 * visitor can change it on their screen, and nothing of theirs is kept.
 *
 * What the agent sends is data (usePageData), never state.
 */
export function usePageState<T>(key: string, initial: T): [T, (next: T | ((old: T) => T)) => void] {
  const value = useKept(key);
  // The initial value of this render, for a setter given a function before anything is
  // kept under key.
  const start = useRef(initial);
  start.current = initial;
  // The same function on every render, as React's own setter is, so an effect that
  // names it doesn't run again for nothing.
  const set = useCallback(
    (next: T | ((old: T) => T)) => {
      const now = keptNow(key);
      const old = (now === undefined ? start.current : now) as T;
      keep(key, typeof next === "function" ? (next as (old: T) => T)(old) : next);
    },
    [key],
  );
  return [(value === undefined ? initial : value) as T, set];
}

/**
 * Renders Markdown the agent sent as data. Raw HTML is ignored. Links in it show as text,
 * because only an address sent as a value of its own opens (through the hub), and images
 * don't load inside sealed pages.
 */
export function Markdown({ children }: { children: string }) {
  return (
    <div className="hk-markdown">
      <ReactMarkdown
        components={{
          a: ({ children }) => (
            <span className="underline decoration-dotted" title="Links in this text don't open">
              {children}
            </span>
          ),
          img: ({ alt }) => (
            <span className="text-muted-foreground italic">
              {alt ? `[image: ${alt}]` : "[image]"}
            </span>
          ),
        }}
      >
        {children}
      </ReactMarkdown>
    </div>
  );
}

function Notice({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mx-auto max-w-xl p-8 text-sm">
      <p className="font-semibold">{title}</p>
      <div className="mt-2 text-muted-foreground">{children}</div>
    </div>
  );
}

function Failure({ message }: { message: string }) {
  return (
    <Notice title="This page failed to render">
      <p>The agent that made this page can fix it. Send it this message:</p>
      <pre className="mt-3 overflow-auto rounded-md border bg-muted p-3 font-mono text-xs whitespace-pre-wrap text-foreground">
        {message}
      </pre>
    </Notice>
  );
}

function showFailureWithoutReact(message: string) {
  const root = document.getElementById("root");
  if (!root) return;
  const pre = document.createElement("pre");
  pre.textContent = `This page failed to render:\n\n${message}`;
  pre.style.cssText = "margin:2rem;white-space:pre-wrap;font:12px ui-monospace,monospace";
  root.replaceChildren(pre);
}

class ErrorBoundary extends Component<{ children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {};

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(error, info.componentStack);
  }

  render() {
    if (this.state.error)
      return <Failure message={String(this.state.error.message || this.state.error)} />;
    return this.props.children;
  }
}

function Host({ Page }: { Page: ComponentType }) {
  const delivery = useSyncExternalStore(subscribe, snapshot);
  if (!delivery) return null; // the hub sends data right after ui/ready
  if (delivery.waiting && delivery.reason === "new_layout") {
    return (
      <Notice title="Waiting for data in the new layout">
        This page has a new layout, and the agent hasn't sent data in its new shape yet. It appears
        here after the agent's next run.
      </Notice>
    );
  }
  if (delivery.waiting) {
    return (
      <Notice title="Waiting for the first data">
        The agent hasn't sent data for this page yet. It appears here after the agent's next run.
      </Notice>
    );
  }
  return <Page />;
}

/** Called by the hub's wrapper around every page; pages don't call it. */
export function mount(Page: ComponentType) {
  const el = document.getElementById("root");
  if (!el) throw new Error("missing #root");
  // No type check on Page: memo() and forwardRef() components are objects. React reports
  // anything that isn't a component, and the error boundary shows it.
  mounted = true;
  createRoot(el).render(
    <ErrorBoundary>
      <Host Page={Page} />
    </ErrorBoundary>,
  );
  post("ui/ready");
}
