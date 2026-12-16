// When a page's data is from, and whether it's late.

/** How long past "next update due" a page may go before it's called late: a run takes time. */
export const LATE_AFTER_MS = 10 * 60_000;

/**
 * Whether a page is late: the agent said when its next update was due, and that was more
 * than ten minutes ago. A push since then would have said a new time, or none.
 *
 * @param {string | undefined} nextUpdateDue
 * @param {number} [now]
 */
export function late(nextUpdateDue, now = Date.now()) {
  if (!nextUpdateDue) return false;
  const due = new Date(nextUpdateDue).getTime();
  return Number.isFinite(due) && now - due > LATE_AFTER_MS;
}
