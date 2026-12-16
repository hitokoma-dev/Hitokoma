import { describe, it } from "node:test";
import { ago, marks } from "../static/js/format.js";
import { expect } from "./expect.js";

describe("ago", () => {
  const now = Date.parse("2026-11-16T12:00:00Z");
  const earlier = (ms) => new Date(now - ms).toISOString();

  it("says just now for the last minute", () => {
    expect(ago(earlier(30_000), now)).toBe("just now");
  });

  it("counts minutes, hours and days", () => {
    expect(ago(earlier(20 * 60_000), now)).toMatch(/20/);
    expect(ago(earlier(3 * 3_600_000), now)).toMatch(/3/);
    expect(ago(earlier(2 * 86_400_000), now)).toMatch(/2/);
  });

  it("gives the date after a week", () => {
    expect(ago(earlier(9 * 86_400_000), now)).not.toMatch(/ago/);
  });
});

describe("marks", () => {
  it("splits out bold and code", () => {
    expect(marks("The SEV1 is **INC-2041**, see `checkout-api`.")).toEqual([
      { kind: "text", text: "The SEV1 is " },
      { kind: "strong", text: "INC-2041" },
      { kind: "text", text: ", see " },
      { kind: "code", text: "checkout-api" },
      { kind: "text", text: "." },
    ]);
  });

  it("leaves plain text and unpaired marks as they were written", () => {
    expect(marks("No marks here.")).toEqual([{ kind: "text", text: "No marks here." }]);
    expect(marks("2 * 3 = 6, and **half")).toEqual([
      { kind: "text", text: "2 * 3 = 6, and **half" },
    ]);
  });

  it("reads markup as text", () => {
    expect(marks("**<img src=x onerror=alert(1)>**")).toEqual([
      { kind: "strong", text: "<img src=x onerror=alert(1)>" },
    ]);
  });
});
