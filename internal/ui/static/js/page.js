// A page, as its owner sees it or as a visitor with its share link does.
import { createChat } from "./chat.js";
import { dialogs } from "./dialogs.js";
import { el, openDialog } from "./dom.js";
import { downloads, save } from "./download.js";
import { watchPage } from "./events.js";
import { ago, formatTime } from "./format.js";
import { showPage } from "./frame.js";
import { late } from "./freshness.js";
import { openShare } from "./share.js";

const root = document.getElementById("page");
const holder = document.getElementById("held");
/** Shown in the page's place when its code no longer compiles. */
const broken = el("div", { class: "stage-note stage-broken", hidden: true });
holder.after(broken);
const sample = document.getElementById("sample");
const trouble = document.getElementById("trouble");
const unsaved = document.getElementById("unsaved");
const freshness = document.getElementById("freshness");
const freshnessMore = document.getElementById("freshness-more");
// Under 640 px (hub.css's phone width) the bar keeps some facts under "More". Wider, they
// sit with the rest, before the keys, so Tab meets them in the order they're seen.
const phone = matchMedia("(max-width: 639px)");
const more = document.getElementById("more");
const barMore = document.getElementById("bar-more");
const download = document.getElementById("download");
const heading = document.querySelector(".bar h1");
const name = root.dataset.name;
// A visitor's screen has no owner's controls, and asks at the addresses that take the
// page's share cookie; the owner's take the owner's session.
const visitor = root.dataset.visitor !== undefined;
const remove = document.getElementById("delete");
const share = document.getElementById("share");
// The chat with the page's agent is the owner's alone.
const agent = root.dataset.agent;
const askButton = document.getElementById("ask");
const chat = visitor
  ? null
  : createChat({ name, agent, panel: document.getElementById("chat"), toggle: askButton });
const at = visitor
  ? { data: `/shared/${name}/data`, events: `/shared/${name}/events`, frame: `/frame/s/${name}` }
  : { data: `/p/${name}/data`, events: `/p/${name}/events`, frame: `/frame/p/${name}` };
let title = root.dataset.title;
/** The note the owner opened, so it stays open when the bar is drawn again. */
let openNote = null;

/** What the page shows now, as last fetched. */
let current = null;
/** The data revision the page had when it was opened: anything newer arrived meanwhile. */
let firstRev = null;

const page = showPage(holder, {
  title,
  explainRefusals: !visitor,
  answers: chat ? { agent, send: chat.answer } : undefined,
  // What the page keeps is the owner's: a visitor's changes stay on their screen.
  state: visitor
    ? undefined
    : {
        save: async (body) => {
          const sent = JSON.stringify(body);
          const res = await fetch(`/p/${name}/state`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: sent,
            // Each save outlives the tab, so one under way as it closes still arrives. Such
            // requests may carry 64 KB in all, two at once here (one under way, one sent as
            // the tab closes), and the state goes as escaped text: a bigger one is sent as
            // usual and, as the tab closes, may not arrive.
            keepalive: sent.length < 30_000,
          });
          const answer = await res.json().catch(() => ({}));
          if (!res.ok) {
            const err = new Error(answer.error || `The hub answered ${res.status}.`);
            Object.assign(err, { status: res.status });
            throw err;
          }
          return answer.state_rev;
        },
        onRefused: (why) => {
          unsaved.hidden = why === null;
          unsaved.textContent = "Not kept";
          unsaved.title = why ?? "";
        },
      },
  src: (view) =>
    `${at.frame}?g=${encodeURIComponent(view.page_id)}&r=${encodeURIComponent(view.layout_rev)}`,
  view: async () => {
    const res = await fetch(at.data, { headers: { Accept: "application/json" } });
    if (res.status === 401) {
      // Signed out in another tab, or the sign-in ran out: the page says how to sign in.
      location.reload();
      return null;
    }
    if (res.status === 404) return null; // deleted, or for a visitor no longer shared
    if (!res.ok) throw new Error(`the hub answered ${res.status}`);
    return res.json();
  },
  onView: (view) => {
    if (current && view.page_id !== current.page_id) {
      // The page was deleted and another made under its name. That's another page, with
      // its own agent and conversation: the screen starts again, so nothing typed or
      // opened for the old page can act on the new one.
      location.reload();
      return;
    }
    if (firstRev === null) firstRev = view.data_rev;
    current = view;
    chat?.setPage(view.page_id);
    // An edit can change the title under an open tab.
    if (view.title && view.title !== title) {
      title = view.title;
      heading.textContent = title;
      document.title = `${title} · Hitokoma`;
    }
    if (sample) sample.hidden = !view.sample;
    download.hidden = view.delivery.data === undefined;
    showFreshness(view);
    broken.hidden = !view.broken;
    holder.hidden = view.broken === true;
  },
  // After an upgrade of the hub, the page's code no longer compiles with its kit. The
  // owner is told what's wrong, for the agent to fix; a visitor only that it's unavailable.
  onBroken: (view) => {
    broken.replaceChildren(
      el("p", {
        text: visitor
          ? "This page is unavailable right now."
          : "This page needs updating for this version of Hitokoma. Its data and link are kept. Ask its agent to fix it: get_page shows it what's wrong.",
      }),
      view.compile_error && el("code", { class: "code cut", text: view.compile_error }),
    );
  },
  onTrouble: (on) => {
    trouble.hidden = !on;
  },
  onGone: () => {
    stopWatching();
    current = null;
    if (visitor) {
      // The link no longer opens the page (sharing stopped, a new link, or the page
      // deleted). Loading the address again leaves nothing of the page on screen, its
      // title and any open download among it, and the link's own screen says what happened.
      location.reload();
      return;
    }
    // An open dialog goes with the page: the download's holds its data.
    for (const dialog of document.querySelectorAll("dialog[open]")) dialog.close();
    holder.replaceWith(el("p", { class: "stage-note", text: "This page was deleted." }));
    freshness.replaceChildren();
    freshnessMore.replaceChildren();
    chat.setPage(null);
    for (const e of [
      sample,
      download,
      share,
      remove,
      more,
      askButton,
      document.getElementById("chat"),
    ]) {
      e.hidden = true;
    }
  },
});

// The hub says when the page changed; the page then looks again. A stamp the page already
// shows needs nothing.
const stopWatching = watchPage(at.events, (stamp) => {
  if (
    stamp &&
    current &&
    !stamp.gone &&
    stamp.page_id === current.page_id &&
    stamp.layout_rev === current.layout_rev &&
    // An event leaves out a revision that's 0, as the view leaves out state_rev.
    (stamp.data_rev ?? 0) === (current.data_rev ?? 0) &&
    (stamp.state_rev ?? 0) === (current.state_rev ?? 0)
  ) {
    return;
  }
  page.refresh();
});

// "Late" and "2 minutes ago" become true, or stop being true, with no word from the hub:
// the bar is redrawn from what's already known. So it is when the screen crosses the
// phone's width.
setInterval(() => {
  if (current) showFreshness(current);
}, 60_000);
phone.addEventListener("change", () => {
  if (current) showFreshness(current);
});

// When the data is from and how its last run went, in the hub's bar: never inside the
// sealed page, which could say anything.
function showFreshness(view) {
  const f = view.freshness;
  const parts = []; // when the data is from, and anything that needs attention
  const rest = []; // what a phone keeps under "More"
  if (f) {
    // Data that arrived while the page was open flashes once.
    const arrived = view.data_rev !== firstRev ? "fresh" : "";
    if (f.run_status === "failed") {
      parts.push(
        el(
          "span",
          { class: "chip chip-warn", title: formatTime(f.received_at) },
          `Last run failed ${ago(f.received_at)}`,
          f.data_as_of ? ` · showing data as of ${formatTime(f.data_as_of)}` : "",
        ),
      );
    } else if (f.data_as_of) {
      if (f.run_status === "partial")
        parts.push(el("span", { class: "chip chip-warn", text: "Partial data" }));
      parts.push(el("span", { class: arrived, text: `Data as of ${formatTime(f.data_as_of)}` }));
    }
    if (late(f.next_update_due)) {
      parts.push(
        el("span", {
          class: "chip chip-warn",
          title: formatTime(f.next_update_due),
          text: `Late: the next update was due ${ago(f.next_update_due)}`,
        }),
      );
    } else if (f.next_update_due) {
      rest.push(el("span", { text: `Next update ${formatTime(f.next_update_due)}` }));
    }
    if (f.change_note) {
      // The agent's note on what changed this run: cut short until it's asked for.
      const note = el("button", {
        class: "note",
        type: "button",
        "aria-expanded": String(openNote === f.change_note),
        title: "Show the whole note",
        text: `“${f.change_note}”`,
        onclick: () => {
          openNote = openNote === f.change_note ? null : f.change_note;
          note.setAttribute("aria-expanded", String(openNote === f.change_note));
        },
      });
      rest.push(note);
    }
  }
  if (phone.matches) {
    freshness.replaceChildren(...parts);
    freshnessMore.replaceChildren(...rest);
  } else {
    freshness.replaceChildren(...parts, ...rest);
    freshnessMore.replaceChildren();
  }
}

// On a phone, the rest of the bar opens and closes under "More".
more.addEventListener("click", () => {
  const open = barMore.classList.toggle("is-open");
  more.setAttribute("aria-expanded", String(open));
  more.textContent = open ? "Less" : "More";
});

// "Download data": the files are made here from the data this page delivered to the frame.
download.addEventListener("click", () => {
  if (!current || current.delivery.data === undefined) return;
  // Its dialog takes the one-dialog gate like any other, so a page can't open a link's
  // dialog over it.
  const hold = dialogs.take();
  if (!hold) return;
  const asOf = current.sample ? undefined : current.freshness?.data_as_of;
  const files = downloads(current.delivery.data, title, asOf);
  openDialog({
    labelledBy: "download-title",
    fill: (dialog) => {
      dialog.append(
        el("h2", { id: "download-title", text: "Download data" }),
        el("p", {
          class: "dialog-about",
          text: current.sample
            ? "The sample this page shows until its agent sends data."
            : `The data this page shows${asOf ? `, as of ${formatTime(asOf)}` : ""}.`,
        }),
        el(
          "ul",
          { class: "files" },
          ...files.map((f) =>
            el(
              "li",
              {},
              el(
                "div",
                {},
                el("p", { class: "file-name", text: f.name }),
                el("p", { class: "quiet small", text: f.about }),
              ),
              el("button", {
                class: "key",
                type: "button",
                "aria-label": `Download ${f.name}`,
                text: "Download",
                onclick: () => save(f),
              }),
            ),
          ),
        ),
        el(
          "div",
          { class: "dialog-actions" },
          el("button", {
            class: "key",
            type: "button",
            text: "Close",
            onclick: () => dialog.close(),
          }),
        ),
      );
      return null; // the browser starts on the first file's Download
    },
    onClose: () => dialogs.release(hold),
  });
});

// "Share": the page's secret, read-only link.
share?.addEventListener("click", () => {
  if (!current) return;
  openShare({ name, pageId: current.page_id, sample: current.sample, agent });
});

// "Delete": it stands apart and says it can't be undone.
remove?.addEventListener("click", () => {
  if (!current) return;
  const hold = dialogs.take();
  if (!hold) return;
  // The page this dialog asks about, by its hidden id and its title, fixed now: if the
  // screen moves on to a page that took the name while the dialog is up, that page isn't
  // the one deleted.
  const id = current.page_id;
  const asked = title;
  openDialog({
    labelledBy: "delete-title",
    fill: (dialog) => {
      const problem = el("p", { class: "dialog-error", role: "alert", hidden: true });
      const cancel = el("button", {
        class: "key",
        type: "button",
        text: "Cancel",
        onclick: () => dialog.close(),
      });
      const confirm = el("button", {
        class: "key key-danger",
        type: "button",
        text: "Delete this page",
        onclick: async () => {
          confirm.disabled = true;
          try {
            const res = await fetch(`/p/${name}/delete`, {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ id }),
            });
            if (res.ok || res.status === 404) {
              location.assign("/");
              return;
            }
            const answer = await res.json().catch(() => ({}));
            problem.textContent = answer.error ?? `The hub answered ${res.status}.`;
          } catch {
            problem.textContent = "Can't reach the hub. Try again.";
          }
          problem.hidden = false;
          confirm.disabled = false;
        },
      });
      dialog.append(
        el("h2", { id: "delete-title", text: `Delete “${asked}”?` }),
        el("p", {
          class: "dialog-about",
          text: "Its link stops working, for you and for anyone you shared it with, and its data and messages are deleted. This can't be undone.",
        }),
        problem,
        el("div", { class: "dialog-actions" }, cancel, confirm),
      );
      return cancel;
    },
    onClose: () => dialogs.release(hold),
  });
});
