import { describe, it } from "node:test";
import { LATE_AFTER_MS, late } from "../static/js/freshness.js";
import { expect } from "./expect.js";

describe("late", () => {
  const due = "2026-11-20T09:00:00Z";
  const at = (ms) => new Date(due).getTime() + ms;

  it("is late only once the update is more than ten minutes overdue", () => {
    expect(late(due, at(-60_000))).toBe(false);
    expect(late(due, at(LATE_AFTER_MS))).toBe(false);
    expect(late(due, at(LATE_AFTER_MS + 1))).toBe(true);
  });

  it("is never late without a due time", () => {
    expect(late(undefined, at(86_400_000))).toBe(false);
    expect(late("not a time", at(86_400_000))).toBe(false);
  });
});
