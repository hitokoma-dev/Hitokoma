import { describe, it, mock } from "node:test";
import { dialogs } from "../static/js/dialogs.js";
import { createGate, PAUSE_AFTER_CLOSE_MS, QUIET_AFTER_CANCEL_MS } from "../static/js/gate.js";
import { expect } from "./expect.js";

// A gate whose dialogs open and close as the hub's do: show takes the one-dialog gate,
// and close gives it back and tells the gate how it ended.
let clock = 1_000_000;
function setup() {
  // Each test starts well after the last one's dialogs closed: the pause after a close is
  // kept by the hub's dialogs as a whole, and they're shared here as they are on a page.
  clock += 1_000_000;
  mock.timers.enable({ apis: ["setTimeout", "Date"], now: clock });
  const shown = [];
  let hold = null;
  const gate = createGate((request) => {
    hold = dialogs.take();
    if (!hold) return false;
    shown.push(request);
    return true;
  });
  const close = (saidNo) => {
    dialogs.release(hold);
    hold = null;
    gate.closed(saidNo);
  };
  return { gate, shown, close };
}

describe("the gate a page's requests pass through", () => {
  it("shows one dialog at a time", () => {
    const { gate, shown, close } = setup();
    gate.request("a");
    gate.request("b"); // while a's dialog is open
    expect(shown).toEqual(["a"]);
    close(false);
    mock.timers.reset();
  });

  it("ignores the page for ten seconds after the reader says no", () => {
    const { gate, shown, close } = setup();
    gate.request("a");
    close(true);
    gate.request("b");
    mock.timers.tick(QUIET_AFTER_CANCEL_MS - 1);
    gate.request("c");
    expect(shown).toEqual(["a"]); // neither shown, and neither kept for later
    mock.timers.tick(1);
    gate.request("d");
    expect(shown).toEqual(["a", "d"]);
    close(false);
    mock.timers.reset();
  });

  it("keeps one request through the second after any other close", () => {
    const { gate, shown, close } = setup();
    gate.request("a");
    close(false);
    gate.request("b");
    gate.request("c"); // the later one is the one kept
    expect(shown).toEqual(["a"]);
    mock.timers.tick(PAUSE_AFTER_CLOSE_MS);
    expect(shown).toEqual(["a", "c"]);
    close(false);
    mock.timers.reset();
  });

  it("drops a kept request when new data or a new frame arrives", () => {
    const { gate, shown, close } = setup();
    gate.request("a");
    close(false);
    gate.request("b");
    gate.drop();
    mock.timers.tick(PAUSE_AFTER_CLOSE_MS);
    expect(shown).toEqual(["a"]);
    mock.timers.reset();
  });

  it("drops a kept request if another dialog came and went meanwhile", () => {
    const { gate, shown, close } = setup();
    gate.request("a");
    close(false);
    gate.request("b");
    dialogs.release(dialogs.take()); // the data download's dialog, opened and closed
    mock.timers.tick(PAUSE_AFTER_CLOSE_MS);
    expect(shown).toEqual(["a"]);
    mock.timers.reset();
  });

  it("waits a second after any of the hub's dialogs closes, not only its own", () => {
    const { gate, shown, close } = setup();
    dialogs.release(dialogs.take()); // the owner closed Delete or Download
    gate.request("a");
    expect(shown).toEqual([]); // not under the click that closed it
    mock.timers.tick(PAUSE_AFTER_CLOSE_MS);
    expect(shown).toEqual(["a"]);
    close(false);
    mock.timers.reset();
  });

  it("stays shut while another part of the hub has a dialog open", () => {
    const { gate, shown } = setup();
    const other = dialogs.take();
    gate.request("a");
    expect(shown).toEqual([]);
    dialogs.release(other);
    mock.timers.tick(PAUSE_AFTER_CLOSE_MS);
    gate.request("b");
    expect(shown).toEqual(["b"]);
    mock.timers.reset();
  });
});
