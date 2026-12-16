// A page in its sealed frame: keeping the frame in step with the page's layout, and
// deciding what becomes of the requests the page sends out of it.
import { checkAnswer } from "./answers.js";
import { connectFrame } from "./bridge.js";
import { dialogs } from "./dialogs.js";
import { el, openDialog } from "./dom.js";
import { createGate } from "./gate.js";
import { checkLink } from "./links.js";
import { createSaver, MAX_STATE } from "./state.js";

/**
 * Shows a page in holder and keeps it current.
 *
 * view() fetches what the page shows now: { page_id, layout_rev, delivery, ... }, or null
 * when the page is gone. It throws when the hub can't be asked, and then the page is
 * asked again shortly. The frame's address names the page's hidden id and its layout's
 * revision; the hub serves the frame only while both are current. So after an edit, or
 * after the name passed to another page, the frame is made again, and data is never
 * handed to a layout it wasn't checked against.
 *
 * @param {HTMLElement} holder
 * @param {{
 *   title: string,
 *   src: (view: { page_id: string, layout_rev: number }) => string,
 *   view: () => Promise<any>,
 *   onView?: (view: any) => void,
 *   onGone?: () => void,
 *   onBroken?: (view: any) => void,
 *   onTrouble?: (trouble: boolean) => void,
 *   explainRefusals?: boolean,
 *   answers?: { agent: string, send: (pageId: string, key: string, action: string, item?: string) => Promise<unknown> },
 *   state?: {
 *     save: (body: { id: string, layout_rev: number, state: string }, last: boolean) => Promise<number>,
 *     onRefused?: (why: string | null) => void,
 *   },
 * }} options explainRefusals: tell the page's owner why a link can't open or an answer
 *   can't be sent. Anyone else sees nothing then. answers: how the page's buttons send
 *   their answers, for the owner; without it a button's request is ignored. state: how
 *   what the page keeps is saved, for the owner (onRefused says why a save wasn't kept, or
 *   null once one is); without it the page's state stays on this screen.
 */
export function showPage(holder, options) {
  /** @type {{ id: string, rev: number, frame: HTMLIFrameElement, conn: ReturnType<typeof connectFrame>, sample: boolean } | null} */
  let mounted = null;
  let lastMount = 0;
  let retry = 0;
  let stale = false; // the mounted frame said it's stale, and is being replaced
  let again = 0; // the timer that asks again after the hub couldn't be reached
  let failures = 0;
  /** @type {symbol | null} The hold on the one-dialog gate while this page's dialog shows. */
  let held = null;

  // A link the page asked to open. The check is made now, against the data this page
  // delivered to the frame, and what the dialog shows is fixed when it opens.
  const showLink = (req) => {
    const check = checkLink(req.url, req.delivered);
    if (!check.ok && !options.explainRefusals) return false;
    held = dialogs.take();
    if (!held) return false;
    openDialog({
      labelledBy: "link-title",
      fill: (dialog) =>
        check.ok ? askToOpen(dialog, check) : explainRefusal(dialog, req.url, check),
      onClose: (value) => {
        dialogs.release(held);
        held = null;
        // Escape closes it as a Cancel. A refusal's Close has nothing to say no to.
        gate.closed(check.ok && value !== "open");
      },
    });
    return true;
  };
  // A button's answer the page asked to send. As with a link, the check is made now,
  // against the data this page delivered to the frame, and what the dialog shows is fixed
  // when it opens: the answer, and the page it's for.
  const showAnswer = (req) => {
    const check = checkAnswer(req.action, req.item, req.delivered);
    if (!check.ok && !options.explainRefusals) return false;
    held = dialogs.take();
    if (!held) return false;
    const { agent, send } = options.answers;
    // The frame that asked: its page, and whether what it was shown is the sample. Not
    // what the hub knows now: during a change of layout the old frame is still on screen
    // for a moment, showing what it was given. On the sample nothing is sent, and the
    // dialog shows what the button would ask.
    const from = req.from;
    const pageId = from.id;
    const sample = from.sample;
    let sending = false;
    let sent = false;
    openDialog({
      labelledBy: "answer-title",
      fill: (dialog) => {
        if (!check.ok) return explainAnswerRefusal(dialog, check);
        if (sample) return previewAnswer(dialog, check, agent);
        return askToSend(dialog, check, agent, {
          send: (key) => send(pageId, key, check.action, check.item),
          busy: (on) => {
            sending = on;
          },
          done: () => {
            sent = true;
            // The button says "Sent", if the frame it's in is still the one on screen.
            if (mounted === from) from.conn.answered(check.action, check.item);
          },
        });
      },
      // Closed while the answer is on its way, the dialog would leave the owner not
      // knowing whether it went, and a failure would have nowhere to be said.
      onCancel: (event) => {
        if (sending) event.preventDefault();
      },
      keepOpen: () => sending,
      onClose: () => {
        dialogs.release(held);
        held = null;
        // Cancel, or Escape, on a real ask is a no. A preview, a refusal and a sent answer
        // have nothing to say no to.
        gate.closed(check.ok && !sample && !sent);
      },
    });
    return true;
  };
  const gate = createGate((request) =>
    request.answer ? showAnswer(request.answer) : showLink(request.link),
  );

  const unmount = () => {
    if (!mounted) return;
    // A save for the old layout would be refused: one not sent yet is lost, and the owner
    // is told.
    if (mounted.saver?.pending()) {
      options.state?.onRefused?.(
        "This page was changed while it was open, so what was just done on it wasn't kept.",
      );
    }
    mounted.saver?.stop();
    mounted.conn.stop();
    mounted.frame.remove();
    mounted = null;
    // The old frame's requests go with it. The quiet after a Cancel stays.
    gate.drop();
  };

  const mount = (view) => {
    unmount();
    lastMount = Date.now();
    stale = false;
    const frame = document.createElement("iframe");
    frame.title = options.title;
    // Forms so a page's own form works: the frame's policy sends a submission nowhere.
    frame.setAttribute("sandbox", "allow-scripts allow-forms");
    // This frame: its page and layout, its connection, whether it has had its first data
    // (ready) and whether that data is the page's sample, the revisions of the data and of
    // the state it has, what saves its state, and the latest save it was told wasn't kept.
    const here = {
      id: view.page_id,
      rev: view.layout_rev,
      frame,
      conn: null,
      ready: false,
      sample: false,
      dataRev: -1,
      stateRev: 0,
      saver: null,
      refusedN: 0,
    };
    if (options.state) {
      const state = options.state;
      here.saver = createSaver({
        save: (json, last) => state.save({ id: here.id, layout_rev: here.rev, state: json }, last),
        saved: (n, rev) => {
          here.stateRev = Math.max(here.stateRev, rev);
          here.conn?.stateSaved(n);
          // An older save going through doesn't take back what a newer one was told.
          if (n > here.refusedN) state.onRefused?.(null);
          catchUp(here);
        },
        refused: (n, err) => {
          here.conn?.stateSaved(n);
          here.refusedN = Math.max(here.refusedN, n);
          state.onRefused?.(err.message);
          if (/** @type {{ status?: number }} */ (err).status === 409) refresh(); // an edit: the new layout
        },
      });
    }
    // A page can say it's ready as often as it likes. The hub fetches for it at most once
    // a second, so a page can't make the owner's browser hammer the hub.
    let asked = 0;
    const conn = connectFrame(
      frame,
      async () => {
        if (Date.now() - asked < 1000) return undefined;
        asked = Date.now();
        // The frame is ready: fetch what it shows. If the layout moved on meanwhile, this
        // frame is the wrong one for that data, so it's replaced and gets nothing.
        const now = await load();
        if (!now) return undefined;
        if (now.page_id !== here.id || now.layout_rev !== here.rev) {
          remount(now);
          return undefined;
        }
        here.ready = true;
        return firstDelivery(here, now);
      },
      {
        onLink: (link) => gate.request({ link }),
        // Only where answers can be sent: a visitor's page asks in vain.
        onAnswer: options.answers
          ? (answer) => gate.request({ answer: { ...answer, from: here } })
          : undefined,
        // Only the owner's state is kept: a visitor's page asks in vain, as for answers.
        onSaveState: here.saver ? (req) => offerState(here, req) : undefined,
        // The hub served this frame a notice, not the page: make the frame anew, from a
        // fresh look. remount keeps that to once a second.
        onStale: async () => {
          if (stale) return;
          stale = true;
          const now = await load();
          if (now) remount(now);
        },
      },
    );
    here.conn = conn;
    mounted = here;
    holder.append(frame);
    frame.src = options.src(view); // only after the listener is in place
  };

  // The data, with what the page keeps, so the page never renders without it.
  const firstDelivery = (here, view) => {
    here.sample = view.sample === true;
    here.dataRev = view.data_rev;
    here.stateRev = view.state_rev ?? 0;
    return { ...view.delivery, state: view.state ?? null };
  };

  // What the page asks to keep: its whole state as JSON text, and the number of the ask.
  // The hub checks it again; this only spares it what can't be kept.
  const offerState = (here, req) => {
    if (typeof req.json !== "string" || !Number.isSafeInteger(req.n)) return;
    if (req.json.length > MAX_STATE) {
      here.conn?.stateSaved(req.n);
      here.refusedN = Math.max(here.refusedN, req.n);
      options.state?.onRefused?.(
        "This page tried to keep more than 32 KB, so what was just done on it wasn't kept. Its agent can make it keep less.",
      );
      return;
    }
    here.saver?.offer(req.json, req.n);
  };

  // Another tab, or the agent with an edit, changed what the page keeps: the frame takes
  // it, unless a change of its own is waiting to be saved. That change is newer, and the
  // save that holds it comes back here when it's done.
  const catchUp = (here) => {
    if (mounted !== here || !newest || (here.saver && !here.saver.idle())) return;
    if (newest.page_id !== here.id || newest.layout_rev !== here.rev) return;
    const rev = newest.state_rev ?? 0;
    if (rev <= here.stateRev) return;
    here.stateRev = rev;
    here.conn.state(newest.state ?? null);
  };

  // A page can ask to be made again by saying it's stale, so that's kept to once a second.
  const remount = (view) => {
    const wait = lastMount + 1000 - Date.now();
    clearTimeout(retry);
    if (wait > 0) retry = window.setTimeout(() => mount(view), wait);
    else mount(view);
  };

  // One look at the hub at a time: whoever asks while one is under way gets its answer.
  // Two answers arriving out of order would otherwise put an older view over a newer one.
  /** @type {Promise<any> | null} */
  let looking = null;
  let lookAgain = false;
  /** @type {{ page_id: string, layout_rev: number, data_rev: number } | null} */
  let newest = null;
  const load = () => {
    if (!looking) {
      looking = look().finally(() => {
        looking = null;
        // Something changed while this look was under way, and its answer may be from
        // before the change: look once more. This holds whoever started the look, a frame
        // saying it's ready as much as the hub saying the page changed.
        if (lookAgain) {
          lookAgain = false;
          refresh();
        }
      });
    }
    return looking;
  };

  const look = async () => {
    let view;
    try {
      view = await options.view();
    } catch {
      // The hub couldn't be asked: a restart, or the network. What's on screen stays, and
      // the page asks again, a little later each time, up to every half minute.
      failures++;
      options.onTrouble?.(true);
      clearTimeout(again);
      again = window.setTimeout(refresh, Math.min(2000 * 2 ** (failures - 1), 30000));
      return null;
    }
    if (failures > 0) {
      failures = 0;
      options.onTrouble?.(false);
    }
    if (!view) {
      unmount();
      options.onGone?.();
      return null;
    }
    // A page's revisions only rise. An answer older than one already shown is dropped.
    if (
      newest &&
      newest.page_id === view.page_id &&
      (view.layout_rev < newest.layout_rev ||
        (view.layout_rev === newest.layout_rev &&
          (view.data_rev < newest.data_rev || (view.state_rev ?? 0) < (newest.state_rev ?? 0))))
    ) {
      return null;
    }
    newest = view;
    options.onView?.(view);
    // The page's code no longer compiles with this hub's kit: there's no frame to show.
    // The caller says so in its place; an edit that compiles brings the page back.
    if (view.broken) {
      unmount();
      options.onBroken?.(view);
      return null;
    }
    return view;
  };

  /** Looks again: makes the frame anew if the layout changed, or hands it the new data. */
  const refresh = async () => {
    // A look is under way and may have been answered before what prompted this one: look
    // once more when it's done.
    if (looking) {
      lookAgain = true;
      return;
    }
    const view = await load();
    if (!view) return;
    if (!mounted || mounted.id !== view.page_id || mounted.rev !== view.layout_rev) {
      remount(view);
      return;
    }
    // A frame that hasn't had its first data (its ready went unanswered, say, while the
    // hub couldn't be reached) is given it whole. Otherwise only new data, or the sample in
    // its place, is handed over, and a request kept from before was about the old data. A
    // save of the page's state changes neither, so the page isn't handed its data again
    // for one.
    if (!mounted.ready) {
      mounted.conn.deliver(firstDelivery(mounted, view));
      return;
    }
    if (view.data_rev !== mounted.dataRev || (view.sample === true) !== mounted.sample) {
      gate.drop();
      mounted.sample = view.sample === true;
      mounted.dataRev = view.data_rev;
      mounted.conn.deliver(view.delivery);
    }
    catchUp(mounted);
  };

  // A tab that closes saves what's waiting, in a request that outlives it.
  window.addEventListener("pagehide", () => mounted?.saver?.flush());

  refresh();
  return { refresh };
}

// The hub's own dialog, outside the sealed page, for a link the page asked to open. It
// shows the site and the whole address and says nothing about safety: the reader decides.
// Cancel has the focus. "Open in a new tab" is a real link with noopener and noreferrer,
// so the source never learns which page sent the reader and can't reach back into the hub.
function askToOpen(dialog, check) {
  const cancel = el("button", {
    class: "key",
    type: "button",
    text: "Cancel",
    onclick: () => dialog.close("cancel"),
  });
  dialog.append(
    el("h2", { id: "link-title", text: "Open this link?" }),
    el(
      "p",
      { class: "dialog-about" },
      "The page asked to open an address from its data, on ",
      el("strong", { class: "dialog-site", text: check.site }),
      ":",
    ),
    el("p", { class: "dialog-quote cut", text: check.url }),
    el(
      "div",
      { class: "dialog-actions" },
      cancel,
      el("a", {
        class: "key key-main",
        href: check.url,
        target: "_blank",
        rel: "noopener noreferrer",
        text: "Open in a new tab",
        // Closed after the click, so the browser follows the link first.
        onclick: () => setTimeout(() => dialog.close("open"), 0),
      }),
    ),
  );
  return cancel;
}

// Why a link can't open, for the page's owner, who can tell the agent.
function explainRefusal(dialog, url, check) {
  const shown = typeof url === "string" ? url.slice(0, 300) : "(not an address)";
  const close = el("button", {
    class: "key",
    type: "button",
    text: "Close",
    onclick: () => dialog.close("cancel"),
  });
  dialog.append(
    el("h2", { id: "link-title", text: "This link can't open" }),
    el("p", { class: "dialog-about", text: check.reason }),
    el("p", { class: "dialog-quote cut", text: shown }),
    el("p", {
      class: "dialog-note",
      text: "Only you see this; a visitor with a shared link sees nothing happen. To link a source, the agent sends its address in the data, as a value of its own.",
    }),
    el("div", { class: "dialog-actions" }, close),
  );
  return close;
}

// What an answer says, in the hub's own words: its action and the item it's about, never
// the label the page put on its button.
function answerBox(check) {
  return el(
    "dl",
    { class: "dialog-answer cut" },
    el("dt", { text: "Answer" }),
    el("dd", { text: check.action }),
    check.item !== undefined && el("dt", { text: "About" }),
    check.item !== undefined && el("dd", { text: check.item }),
  );
}

// The hub's own dialog for a button's answer. Cancel has the focus. Send can be pressed
// again after a failure, and it's still the one answer: its key is made once.
function askToSend(dialog, check, agent, { send, busy, done }) {
  const key = `a-${crypto.randomUUID()}`;
  const problem = el("p", { class: "dialog-error", role: "alert", hidden: true });
  const cancel = el("button", {
    class: "key",
    type: "button",
    text: "Cancel",
    onclick: () => dialog.close(),
  });
  const confirm = el("button", {
    class: "key key-main",
    type: "button",
    text: "Send",
    onclick: async () => {
      cancel.disabled = confirm.disabled = true;
      problem.hidden = true;
      busy(true);
      try {
        await send(key);
      } catch (err) {
        problem.textContent = err.message;
        problem.hidden = false;
        cancel.disabled = confirm.disabled = false;
        busy(false);
        return;
      }
      busy(false);
      // Sent: the page's button says so, and the chat shows the answer.
      done();
      dialog.close();
    },
  });
  dialog.append(
    el("h2", { id: "answer-title", text: `Send this to ${agent}?` }),
    answerBox(check),
    el("p", {
      class: "dialog-note",
      text: `${agent} gets exactly this, and its reply comes to the chat. The button's wording is the page's own.`,
    }),
    problem,
    el("div", { class: "dialog-actions" }, cancel, confirm),
  );
  return cancel;
}

// On the sample a button sends nothing: this shows what it will ask once there's data.
function previewAnswer(dialog, check, agent) {
  const close = el("button", {
    class: "key",
    type: "button",
    text: "Close",
    onclick: () => dialog.close(),
  });
  dialog.append(
    el("h2", { id: "answer-title", text: "Nothing is sent from the sample" }),
    el("p", {
      class: "dialog-about",
      text: `This page shows its sample. Once ${agent} has sent data, this button asks you to send:`,
    }),
    answerBox(check),
    el("div", { class: "dialog-actions" }, close),
  );
  return close;
}

// Why an answer can't be sent, for the page's owner, who can tell the agent.
function explainAnswerRefusal(dialog, check) {
  const close = el("button", {
    class: "key",
    type: "button",
    text: "Close",
    onclick: () => dialog.close(),
  });
  dialog.append(
    el("h2", { id: "answer-title", text: "This answer can't be sent" }),
    el("p", { class: "dialog-about", text: check.reason }),
    el("p", {
      class: "dialog-note",
      text: "Only you see this. A button answers with AnswerButton, about a value from the page's data.",
    }),
    el("div", { class: "dialog-actions" }, close),
  );
  return close;
}
