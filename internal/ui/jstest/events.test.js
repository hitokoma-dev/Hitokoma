// The stream that keeps an open page current, with a stand-in for the browser's EventSource.
import { afterEach, beforeEach, describe, it, mock } from "node:test";
import { expect } from "./expect.js";

class Source {
  static CLOSED = 2;
  /** @type {Source} */
  static last;
  readyState = 1;
  constructor(url) {
    this.url = url;
    Source.last = this;
  }
  addEventListener() {}
  close() {
    this.readyState = Source.CLOSED;
  }
  /** The stream broke; the browser will reconnect unless the hub refused. */
  breaks(refused = false) {
    if (refused) this.readyState = Source.CLOSED;
    this.onerror();
  }
}

let watchPage;
let looks;
let stop;

beforeEach(async () => {
  mock.timers.enable({ apis: ["setInterval", "Date"] });
  globalThis.document = { hidden: false, addEventListener() {}, removeEventListener() {} };
  globalThis.EventSource = Source;
  ({ watchPage } = await import("../static/js/events.js"));
  looks = 0;
  stop = watchPage("/shared/signups/events", (stamp) => {
    if (stamp === null) looks++;
  });
});
afterEach(() => {
  stop();
  mock.timers.reset();
});

describe("a page's stream breaking", () => {
  it("makes the page look at once: that's how the hub says access ended", () => {
    Source.last.breaks();
    expect(looks).toBe(1);
  });

  it("makes it look again when the hub refuses the reconnect", () => {
    // The stream ended while the page could still be seen, so the first look found
    // nothing wrong. Sharing stopped before the browser reconnected.
    Source.last.breaks();
    Source.last.breaks(true);
    expect(looks).toBe(2);
    // Refused for good: from here the page asks on a timer.
    mock.timers.tick(15_000);
    expect(looks).toBe(3);
  });

  it("looks once, not on every failed reconnect, while the hub is down", () => {
    Source.last.breaks();
    Source.last.breaks();
    expect(looks).toBe(1);
    Source.last.breaks(); // the third in a row: the timer takes over
    mock.timers.tick(15_000);
    expect(looks).toBe(2);
  });

  it("stops for good when the page is gone", () => {
    stop();
    mock.timers.tick(60_000);
    expect(looks).toBe(0);
    expect(Source.last.readyState).toBe(Source.CLOSED);
  });
});
