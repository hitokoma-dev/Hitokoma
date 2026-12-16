import { describe, it, mock } from "node:test";
import { createSaver, SAVE_EVERY_MS } from "../static/js/state.js";
import { expect } from "./expect.js";

// A saver whose requests the test answers: each save waits until the test settles it.
function setup() {
  mock.timers.enable({ apis: ["setTimeout", "Date"], now: 5_000_000 });
  const sent = [];
  const said = [];
  let rev = 0;
  const saver = createSaver({
    save: (json, last) =>
      new Promise((resolve, reject) => {
        sent.push({ json, last, ok: () => resolve(++rev), no: (e) => reject(e) });
      }),
    saved: (n, r) => said.push(`saved ${n} as ${r}`),
    refused: (n, e) => said.push(`refused ${n}: ${e.message}`),
  });
  return { saver, sent, said };
}

// Lets the saver's awaits run.
const settle = () => new Promise((r) => setImmediate(r));

describe("the saver of a page's state", () => {
  it("saves at once, then at most once a second, and only the latest", async () => {
    const { saver, sent, said } = setup();
    saver.offer('{"a":1}', 1);
    expect(sent.map((s) => s.json)).toEqual(['{"a":1}']);
    for (let n = 2; n <= 1000; n++) saver.offer(`{"a":${n}}`, n);
    sent[0].ok();
    await settle();
    expect(said).toEqual(["saved 1 as 1"]);
    expect(sent).toHaveLength(1); // a second hasn't passed
    mock.timers.tick(SAVE_EVERY_MS);
    await settle();
    expect(sent.map((s) => s.json)).toEqual(['{"a":1}', '{"a":1000}']);
    sent[1].ok();
    await settle();
    expect(said).toEqual(["saved 1 as 1", "saved 1000 as 2"]);
    expect(saver.idle()).toBe(true);
    mock.timers.reset();
  });

  it("isn't busy any more when it says a save is done", async () => {
    mock.timers.enable({ apis: ["setTimeout", "Date"], now: 9_000_000 });
    const idle = [];
    const saver = createSaver({
      save: async () => 1,
      saved: () => idle.push(saver.idle()),
      refused: () => {},
    });
    saver.offer('{"a":1}', 1);
    await settle();
    expect(idle).toEqual([true]);
    mock.timers.reset();
  });

  it("sends one save at a time, however slow the hub is", async () => {
    const { saver, sent } = setup();
    saver.offer('{"a":1}', 1);
    saver.offer('{"a":2}', 2);
    mock.timers.tick(10 * SAVE_EVERY_MS);
    await settle();
    expect(sent).toHaveLength(1);
    expect(saver.idle()).toBe(false);
    sent[0].ok();
    await settle();
    expect(sent.map((s) => s.json)).toEqual(['{"a":1}', '{"a":2}']);
    mock.timers.reset();
  });

  it("says when a save is refused, and saves what's offered next", async () => {
    const { saver, sent, said } = setup();
    saver.offer('{"a":1}', 1);
    sent[0].no(new Error("too big"));
    await settle();
    expect(said).toEqual(["refused 1: too big"]);
    mock.timers.tick(SAVE_EVERY_MS);
    saver.offer('{"a":2}', 2);
    expect(sent).toHaveLength(2);
    mock.timers.reset();
  });

  it("sends what's waiting as the tab closes, in a request that outlives it", async () => {
    const { saver, sent, said } = setup();
    saver.offer('{"a":1}', 1);
    sent[0].ok();
    await settle();
    saver.offer('{"a":2}', 2); // within the second: it waits
    expect(sent).toHaveLength(1);
    saver.flush();
    expect(sent.map((s) => [s.json, s.last])).toEqual([
      ['{"a":1}', false],
      ['{"a":2}', true],
    ]);
    sent[1].ok(); // a tab the browser kept hears how it went
    mock.timers.tick(SAVE_EVERY_MS);
    await settle();
    expect(sent).toHaveLength(2); // nothing is sent twice
    expect(said).toEqual(["saved 1 as 1", "saved 2 as 2"]);
    mock.timers.reset();
  });

  it("saves nothing more, and says nothing, for a frame that's gone", async () => {
    const { saver, sent, said } = setup();
    saver.offer('{"a":1}', 1);
    saver.offer('{"a":2}', 2);
    saver.stop();
    sent[0].ok();
    mock.timers.tick(SAVE_EVERY_MS);
    await settle();
    expect(sent).toHaveLength(1);
    expect(said).toEqual([]);
    saver.offer('{"a":3}', 3);
    expect(sent).toHaveLength(1);
    mock.timers.reset();
  });
});
