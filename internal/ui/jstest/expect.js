// The few checks the browser scripts' tests use, over node:assert, so the tests read as
// they did when they were written.
import assert from "node:assert/strict";

export function expect(actual, message) {
  const checks = (not) => ({
    toBe: (want) => (not ? assert.notStrictEqual : assert.strictEqual)(actual, want, message),
    toEqual: (want) =>
      (not ? assert.notDeepStrictEqual : assert.deepStrictEqual)(actual, want, message),
    toBeNull: () => (not ? assert.notStrictEqual : assert.strictEqual)(actual, null, message),
    toBeUndefined: () =>
      (not ? assert.notStrictEqual : assert.strictEqual)(actual, undefined, message),
    toHaveLength: (n) => assert.strictEqual(actual.length, n, message),
    toMatch: (re) => (not ? assert.doesNotMatch : assert.match)(actual, re, message),
  });
  return { ...checks(false), not: checks(true) };
}
