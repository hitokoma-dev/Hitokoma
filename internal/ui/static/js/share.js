// The owner's "Share" dialog: a page's secret, read-only link.
import { dialogs } from "./dialogs.js";
import { el, openDialog } from "./dom.js";

const ABOUT =
  "Anyone with the link can open this page without signing in. They see every later update, and what you do on the page; what they do on it stays on their screen and isn't kept. They can download all of its data, including anything the page doesn't show.";

/**
 * Opens the dialog. How sharing stands is asked from the hub each time, never remembered:
 * a link copied from a screen that's behind would be a dead one.
 *
 * @param {{ name: string, pageId: string, sample: boolean, agent?: string }} o pageId is
 *   the hidden id of the page this screen shows: every request names it, so a dialog left
 *   open never shares, or shows the link of, a page that has since taken the name.
 *   sample: the page has no data yet. agent: who sends its data, named in what to do.
 */
export function openShare({ name, pageId, sample, agent }) {
  const hold = dialogs.take();
  if (!hold) return;

  const ask = async (action) => {
    const res = action
      ? await fetch(`/p/${name}/share`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ action, id: pageId }),
        })
      : await fetch(`/p/${name}/share?id=${encodeURIComponent(pageId)}`);
    const answer = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(answer.error ?? `The hub answered ${res.status}.`);
    return answer;
  };

  openDialog({
    labelledBy: "share-title",
    fill: (dialog) => {
      const body = el("div", {}, el("p", { class: "dialog-about", text: "Asking the hub…" }));
      dialog.append(el("h2", { id: "share-title", text: "Share this page" }), body);
      const close = (text) =>
        el("button", { class: "key", type: "button", text, onclick: () => dialog.close() });

      // said: what the last change did, read out to a screen reader too.
      const draw = (state, said = "") => {
        const act = (action, after) => async () => {
          for (const b of body.querySelectorAll("button")) b.disabled = true;
          try {
            draw(await ask(action), after);
          } catch (err) {
            // Most likely another tab changed the sharing first: show how it stands now,
            // or, if the hub can't say, the refusal alone. Never what was here before.
            try {
              draw(await ask(), err.message);
            } catch {
              fail(err);
            }
          }
        };
        const notes = [
          sample &&
            `This page has no data yet. A visitor never sees the sample: they're told the page is waiting for its data. Ask ${agent || "its agent"} to send it first.`,
          state.this_machine_only &&
            "This hub's address is on this machine only, so the link opens nowhere else. To share with other people, put the hub behind an https address (a tunnel or a proxy) and start it with -public-url.",
        ]
          .filter(Boolean)
          .map((text) => el("p", { class: "dialog-note", text }));
        const status = el("p", { class: "dialog-note dialog-said", role: "status", text: said });
        let focus;
        if (!state.shared) {
          focus = el("button", {
            class: "key key-main",
            type: "button",
            text: "Create link",
            onclick: act("on"),
          });
          body.replaceChildren(
            el("p", { class: "dialog-about", text: ABOUT }),
            ...notes,
            status,
            el("div", { class: "dialog-actions" }, close("Cancel"), focus),
          );
        } else {
          const field = el("input", {
            class: "field",
            type: "text",
            readonly: true,
            value: state.url,
            "aria-label": "This page's link",
            onfocus: () => field.select(),
          });
          focus = el("button", {
            class: "key key-main",
            type: "button",
            text: "Copy link",
            onclick: async () => {
              try {
                await navigator.clipboard.writeText(state.url);
                focus.textContent = "Copied";
              } catch {
                // No clipboard here: the link is selected, to copy by hand.
                field.focus();
              }
            },
          });
          body.replaceChildren(
            el("p", { class: "dialog-about", text: ABOUT }),
            el("div", { class: "share-link" }, field, focus),
            ...notes,
            status,
            el(
              "div",
              { class: "dialog-actions" },
              el("button", {
                class: "key key-danger",
                type: "button",
                text: "Stop sharing",
                onclick: act("off", "Sharing stopped. The link no longer opens this page."),
              }),
              el("button", {
                class: "key",
                type: "button",
                title: "The link above stops working at once",
                text: "New link",
                onclick: act("new", "This is a new link. The old one no longer opens this page."),
              }),
              close("Close"),
            ),
          );
        }
        focus.focus();
      };

      const fail = (err) => {
        const out = close("Close");
        body.replaceChildren(
          el("p", { class: "dialog-error", role: "alert", text: err.message }),
          el("div", { class: "dialog-actions" }, out),
        );
        out.focus();
      };

      ask().then(draw, fail);
      return null;
    },
    onClose: () => dialogs.release(hold),
  });
}
