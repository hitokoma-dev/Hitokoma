// Saving what a page's code keeps for its owner (usePageState). The sealed frame can't
// send anything; it asks the hub's page, which saves the latest it was given, one save at
// a time and at most one a second, however often the page asks.

/** The longest state the hub's page passes on, in characters; the hub counts bytes. */
export const MAX_STATE = 32 * 1024;

/** Saves are this far apart at the least, so a page can't make the browser hammer the hub. */
export const SAVE_EVERY_MS = 1_000;

/**
 * Makes the saver for one frame. offer(json, n) hands it the page's whole state, as JSON
 * text, and the number of that request; only the latest offered is saved. save(json,
 * last) does the request and answers the state's new revision; last says the tab is
 * closing, so the request must outlive it. saved(n, rev) and refused(n, error) say how
 * the save holding request n went.
 *
 * @param {{
 *   save: (json: string, last: boolean) => Promise<number>,
 *   saved: (n: number, rev: number) => void,
 *   refused: (n: number, error: Error) => void,
 * }} handlers
 */
export function createSaver({ save, saved, refused }) {
  /** @type {{ json: string, n: number } | null} */
  let waiting = null;
  let busy = false;
  let stopped = false;
  let last = -Infinity;
  let timer = 0;

  const run = async () => {
    timer = 0;
    if (busy || !waiting || stopped) return;
    const wait = last + SAVE_EVERY_MS - Date.now();
    if (wait > 0) {
      timer = setTimeout(run, wait);
      return;
    }
    const { json, n } = waiting;
    waiting = null;
    busy = true;
    last = Date.now();
    let rev = 0;
    let failed = null;
    try {
      rev = await save(json, false);
    } catch (err) {
      failed = /** @type {Error} */ (err);
    }
    // Not busy when the callbacks run: one that asks whether anything is still under way
    // gets the truth.
    busy = false;
    if (!stopped) {
      if (failed) refused(n, failed);
      else saved(n, rev);
    }
    if (waiting && !timer) run();
  };

  return {
    /** Takes the page's state to save, in place of any not yet sent. */
    offer(json, n) {
      if (stopped) return;
      waiting = { json, n };
      if (!busy && !timer) run();
    },
    /** Whether nothing is waiting or being saved: state the hub has is then the frame's to take. */
    idle: () => !busy && !waiting,
    /** Whether something is waiting that hasn't been sent. */
    pending: () => waiting !== null,
    /**
     * The tab is closing: what's waiting goes now, in a request that outlives the tab. If
     * the tab comes back (the browser kept it), it hears how that save went, as for any.
     */
    flush() {
      if (!waiting || stopped) return;
      const { json, n } = waiting;
      waiting = null;
      clearTimeout(timer);
      timer = 0;
      save(json, true).then(
        (rev) => !stopped && saved(n, rev),
        (err) => !stopped && refused(n, err),
      );
    },
    /** The frame is gone: nothing more is saved for it, and nothing is said. */
    stop() {
      stopped = true;
      waiting = null;
      clearTimeout(timer);
    },
  };
}
