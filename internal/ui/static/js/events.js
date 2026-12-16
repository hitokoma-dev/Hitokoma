// Keeping an open page current.

/** How often the page asks by itself when the hub's stream can't be relied on. */
const ASK_EVERY_MS = 15_000;
/** The stream says something at least every 25 s; silence this long means it's held back. */
const SILENT_AFTER_MS = 70_000;

/**
 * Watches a page through the hub's event stream, which says when the page's layout or
 * data changed and never carries the data. onChange gets the page's stamp, or null when
 * all that's known is that it's time to look again.
 *
 * - While the tab is hidden the stream is closed; when the tab returns, the page looks
 *   again and the stream reopens. A browser allows only a few streams to one address.
 * - When the stream breaks, the page looks at once: the hub ends a stream when the reader
 *   may no longer see the page.
 * - If the stream fails for good, keeps failing, or goes silent (some tunnels hold
 *   streams back), the page asks on a timer instead, until the stream speaks again.
 *
 * @param {string} url
 * @param {(stamp: { page_id?: string, layout_rev?: number, data_rev?: number, gone?: boolean } | null) => void} onChange
 * @returns {() => void} Stops watching, for good: a page that's gone has nothing to say.
 */
export function watchPage(url, onChange) {
  /** @type {EventSource | null} */
  let source = null;
  let failures = 0;
  let asking = 0;
  let heard = Date.now();

  const askOnATimer = (on) => {
    if (on && !asking) asking = setInterval(() => onChange(null), ASK_EVERY_MS);
    if (!on && asking) {
      clearInterval(asking);
      asking = 0;
    }
  };
  const spoke = () => {
    heard = Date.now();
    failures = 0;
    askOnATimer(false);
  };

  const open = () => {
    if (source || document.hidden) return;
    heard = Date.now();
    source = new EventSource(url);
    source.onmessage = (e) => {
      spoke();
      try {
        onChange(JSON.parse(e.data));
      } catch {
        onChange(null);
      }
    };
    source.addEventListener("tick", spoke);
    source.onerror = () => {
      failures++;
      // Ending the stream is how the hub says the reader may no longer see the page
      // (signed out, sharing stopped), so the page looks at once and doesn't wait to
      // reconnect: when the stream breaks, and again if the hub refuses the reconnect,
      // since access may have ended between the two. A hub that's down fails without
      // refusing, and is asked on frame.js's own schedule.
      const refused = source?.readyState === EventSource.CLOSED;
      if (failures === 1 || refused) onChange(null);
      // The browser reconnects by itself, unless the hub refused: then the stream is
      // closed for good, and asking on a timer takes over.
      if (refused || failures >= 3) askOnATimer(true);
    };
  };
  const close = () => {
    source?.close();
    source = null;
  };

  const onVisibility = () => {
    if (document.hidden) {
      close();
      askOnATimer(false);
      return;
    }
    onChange(null);
    open();
  };
  document.addEventListener("visibilitychange", onVisibility);
  // A stream that's open and says nothing is being held back somewhere on the way.
  const listening = setInterval(() => {
    if (source && !document.hidden && Date.now() - heard > SILENT_AFTER_MS) askOnATimer(true);
  }, ASK_EVERY_MS);
  open();
  return () => {
    document.removeEventListener("visibilitychange", onVisibility);
    clearInterval(listening);
    askOnATimer(false);
    close();
  };
}
