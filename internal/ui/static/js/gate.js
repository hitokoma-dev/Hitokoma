// What a page's requests pass through before the hub shows a dialog for one.
import { dialogs } from "./dialogs.js";

/** After "Cancel", a page's requests are ignored this long, so it can't nag. */
export const QUIET_AFTER_CANCEL_MS = 10_000;
/**
 * After a dialog is done with (opened, sent, or closed without a choice to refuse), the
 * page's next request waits this long, so a click meant for the closing dialog can't land
 * on a new one. One request is kept and shown when the pause ends.
 */
export const PAUSE_AFTER_CLOSE_MS = 1_000;

/**
 * A page asks the hub to open a link or send an answer whenever it likes, click or no
 * click. The gate decides when one of those becomes a dialog:
 *
 * - never while a hub dialog is open, this one's or any other;
 * - not for ten seconds after the reader said no, so a page can't nag;
 * - a second after any other close, of this page's dialog or any other of the hub's,
 *   and then only the one request kept through that second, unless another dialog came
 *   and went or new data arrived meanwhile.
 *
 * The quiet outlives a frame: a new layout of the same page can't nag either.
 *
 * @template R
 * @param {(request: R) => boolean} show Opens the dialog for a request. It returns false
 *   when there's nothing to show; otherwise it has taken the one-dialog gate, and the
 *   caller tells this gate when the dialog closes.
 */
export function createGate(show) {
  let quietUntil = 0;
  let refused = false;
  let showing = false;
  /** @type {{ request: R, taken: number, timer: number } | null} */
  let waiting = null;

  const drop = () => {
    if (waiting) clearTimeout(waiting.timer);
    waiting = null;
  };

  const request = (req) => {
    if (showing || dialogs.open) return;
    // The pause follows any of the hub's dialogs, the download's and the delete's too.
    const now = Date.now();
    const wait = Math.max(quietUntil, dialogs.closedAt + PAUSE_AFTER_CLOSE_MS) - now;
    if (wait > 0) {
      if (refused && quietUntil > now) return;
      drop();
      waiting = {
        request: req,
        taken: dialogs.taken,
        timer: setTimeout(() => {
          const kept = waiting;
          waiting = null;
          // Dropped if another dialog came and went meanwhile; new data or a new frame
          // dropped it already.
          if (kept && kept.taken === dialogs.taken) request(kept.request);
        }, wait),
      };
      return;
    }
    showing = show(req);
  };

  return {
    /** A request from the page. */
    request,
    /**
     * The dialog closed. said_no: the reader was asked and refused (Cancel, or Escape),
     * so the page's requests are ignored for a while. Anything else only pauses them.
     * @param {boolean} saidNo
     */
    closed(saidNo) {
      showing = false;
      refused = saidNo;
      quietUntil = Date.now() + (saidNo ? QUIET_AFTER_CANCEL_MS : PAUSE_AFTER_CLOSE_MS);
    },
    /** New data, or a new frame: a request kept from before was about the old one. */
    drop,
  };
}
