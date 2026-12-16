import { describe, it } from "node:test";
import { dialogs } from "../static/js/dialogs.js";
import { expect } from "./expect.js";

describe("the one-dialog gate", () => {
  it("lets one dialog in at a time", () => {
    const first = dialogs.take();
    expect(first).not.toBeNull();
    expect(dialogs.open).toBe(true);
    expect(dialogs.take()).toBeNull();
    dialogs.release(first);
    expect(dialogs.open).toBe(false);
  });

  it("is freed only by the one holding it", () => {
    const held = dialogs.take();
    dialogs.release(Symbol("someone else"));
    dialogs.release(null);
    expect(dialogs.open).toBe(true);
    dialogs.release(held);
    expect(dialogs.open).toBe(false);
  });

  it("counts every dialog that took it", () => {
    const before = dialogs.taken;
    dialogs.release(dialogs.take());
    expect(dialogs.taken).toBe(before + 1);
    const held = dialogs.take();
    expect(dialogs.take()).toBeNull();
    expect(dialogs.taken).toBe(before + 2);
    dialogs.release(held);
  });

  it("isn't freed again by an old hold", () => {
    const old = dialogs.take();
    dialogs.release(old);
    const now = dialogs.take();
    dialogs.release(old);
    expect(dialogs.open).toBe(true);
    dialogs.release(now);
  });
});
