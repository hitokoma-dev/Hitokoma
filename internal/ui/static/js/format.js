// Times as people read them, in their own time zone.

/**
 * A short local date and time, like "Nov 16, 9:00 AM".
 * @param {string} iso
 */
export function formatTime(iso) {
  return new Date(iso).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}

const units = [
  ["day", 86_400_000],
  ["hour", 3_600_000],
  ["minute", 60_000],
];

/**
 * How long ago, in words: "just now", "20 minutes ago", "yesterday". After a week it's the
 * date and time instead, which reads better than "5 weeks ago".
 *
 * @param {string} iso
 * @param {number} [now]
 */
export function ago(iso, now = Date.now()) {
  const ms = now - new Date(iso).getTime();
  if (ms < 60_000) return "just now";
  if (ms >= 7 * 86_400_000) return formatTime(iso);
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (ms >= size) return rtf.format(-Math.floor(ms / size), unit);
  }
  return "just now";
}

/**
 * Rewrites every <time> the hub rendered, in the reader's own words and time zone: the
 * text says how long ago, and hovering shows the exact time. The hub can't know either.
 *
 * @param {ParentNode} [root]
 */
export function localTimes(root = document) {
  for (const t of root.querySelectorAll("time[datetime]")) {
    const iso = t.getAttribute("datetime");
    if (!iso || Number.isNaN(new Date(iso).getTime())) continue;
    t.textContent = t.dataset.exact === "" ? formatTime(iso) : ago(iso);
    t.title = formatTime(iso);
  }
}

const mark = /\*\*([^*\n]+?)\*\*|`([^`\n]+)`/g;

/**
 * Splits an agent's reply into plain text, bold and code: the **marks** and `marks` models
 * write even when asked for plain text. The chat makes an element of each, so nothing in a
 * reply is ever read as markup. A mark without its pair stays as it was written.
 *
 * @param {string} text
 * @returns {{ kind: "text" | "strong" | "code", text: string }[]}
 */
export function marks(text) {
  const out = [];
  let last = 0;
  for (const m of text.matchAll(mark)) {
    if (m.index > last) out.push({ kind: "text", text: text.slice(last, m.index) });
    out.push(m[1] === undefined ? { kind: "code", text: m[2] } : { kind: "strong", text: m[1] });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push({ kind: "text", text: text.slice(last) });
  return out;
}
