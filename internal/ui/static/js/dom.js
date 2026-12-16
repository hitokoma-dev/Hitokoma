// Building the hub's own elements. Everything is made as elements and text, never as
// markup from a string, so what an agent or a page sends can only ever be text.

/**
 * Makes an element. "class" and "text" set those; a name starting with "on" listens for
 * that event; anything else is an attribute, left off when the value is false or missing.
 *
 * @param {string} tag
 * @param {Record<string, any>} [props]
 * @param {...(Node | string | null | undefined | false)} children
 */
export function el(tag, props = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : v);
  }
  e.append(...children.filter((c) => c !== null && c !== undefined && c !== false));
  return e;
}

/**
 * The hub's one modal: a native <dialog>, opened modal on the body, outside the sealed
 * page. It holds the mechanics only: fill says what the dialog asks and closes it with
 * dialog.close(value); onClose gets that value, once, and the dialog is gone. Whether to
 * show a dialog at all (one at a time, the quiet after Cancel) stays with the callers.
 *
 * @param {{
 *   labelledBy: string,
 *   fill: (dialog: HTMLDialogElement) => HTMLElement | null | undefined,
 *   onClose: (value: string) => void,
 *   onCancel?: (event: Event) => void,
 *   keepOpen?: () => boolean,
 * }} options fill returns where the focus starts, such as Cancel; nothing leaves it to
 *   the browser. keepOpen: while it says so, the dialog can't be closed, as while
 *   something it started is still on its way.
 */
export function openDialog({ labelledBy, fill, onClose, onCancel, keepOpen }) {
  const dialog = el("dialog", { class: "dialog cut", "aria-labelledby": labelledBy });
  const focus = fill(dialog);
  if (onCancel) dialog.addEventListener("cancel", onCancel); // Escape
  let done = false;
  const closed = () => {
    if (done) return;
    // A browser lets Escape, pressed again and again, close a dialog whatever its page
    // says. So a dialog that must stay is shown again, not merely asked to stay.
    if (keepOpen?.()) {
      dialog.showModal();
      return;
    }
    done = true;
    dialog.remove();
    onClose(dialog.returnValue);
  };
  dialog.addEventListener("close", closed);
  // A browser reports a close a moment after it happens. When the hub's own code closes
  // the dialog, what follows is done at once, so that in that moment nothing still takes
  // a dialog to be open: a page's request arriving then is held for the pause after a
  // close, as the gate says, and not ignored.
  const close = dialog.close.bind(dialog);
  dialog.close = (value) => {
    close(value);
    closed();
  };
  document.body.append(dialog);
  dialog.showModal();
  focus?.focus();
  return dialog;
}
