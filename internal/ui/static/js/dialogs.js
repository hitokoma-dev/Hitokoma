// One hub dialog at a time.

/** @type {symbol | null} */
let holder = null;
let takes = 0;
let closedAt = 0;

/**
 * One hub dialog at a time, across the page's links and answers and the data download:
 * while one is open, a request for another is ignored, so a page can't slip its own
 * dialog over the one the reader is deciding about. Whoever takes the gate holds it until
 * they release it, and a release by anyone else changes nothing, so one part of the
 * screen closing never frees the gate while another's dialog is still up.
 */
export const dialogs = {
  /** Whether a dialog holds the gate now. */
  get open() {
    return holder !== null;
  },
  /**
   * How many dialogs have taken the gate so far: a request held for a moment checks it
   * hasn't changed, so it never opens after a dialog that came and went meanwhile.
   */
  get taken() {
    return takes;
  },
  /**
   * Takes the gate for a new dialog, or returns null while another holds it.
   * @returns {symbol | null}
   */
  take() {
    if (holder !== null) return null;
    holder = Symbol("dialog");
    takes++;
    return holder;
  },
  /**
   * When the last dialog closed, whoever's it was: a page's request waits a moment after
   * any of them, so a click meant for a closing dialog can't land on a new one.
   */
  get closedAt() {
    return closedAt;
  },
  /**
   * Gives the gate back; does nothing unless this hold is the one that has it.
   * @param {symbol | null} hold
   */
  release(hold) {
    if (hold === null || holder !== hold) return;
    holder = null;
    closedAt = Date.now();
  },
};
