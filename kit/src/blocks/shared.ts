// Helpers the blocks share: class names, number formats, scrolling into view.

export type Tone = "positive" | "negative";

/** A state's tone, as Status shows it: the colours a page's status dots use. */
export type StatusTone = "positive" | "warning" | "negative" | "neutral";

export const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(" ");

/**
 * Scrolls an element into view, gently unless the reader asked for less motion, or the
 * caller asks for a jump (a long way down a phone's list, where the next touch would stop
 * a smooth scroll halfway).
 */
export function reveal(
  el: Element | null | undefined,
  block: ScrollLogicalPosition = "start",
  jump = false,
) {
  const still = jump || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  el?.scrollIntoView({ behavior: still ? "auto" : "smooth", block });
}

export const plain = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });

export type Row = Record<string, unknown>;

export const text = (v: unknown) => (v === null || v === undefined ? "" : String(v));
