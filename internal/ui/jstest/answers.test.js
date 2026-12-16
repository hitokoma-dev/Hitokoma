import { describe, it } from "node:test";
import { answerText, checkAnswer, length, MAX_ITEM } from "../static/js/answers.js";
import { expect } from "./expect.js";

const data = {
  headline: "2 incidents are open",
  rows: [
    { id: "INC-2041", sev: 1, note: "db is down" },
    { id: "INC-2042", link: "https://tickets.example.com/INC-2042" },
  ],
};

describe("a button's answer", () => {
  it("may be about a value in the page's data, or about nothing", () => {
    expect(checkAnswer("acknowledge", "INC-2041", data)).toEqual({
      ok: true,
      action: "acknowledge",
      item: "INC-2041",
    });
    expect(checkAnswer("refresh", undefined, data)).toEqual({ ok: true, action: "refresh" });
    expect(checkAnswer("refresh", null, data)).toEqual({ ok: true, action: "refresh" });
  });

  it("can't be about something the page made up", () => {
    for (const item of ["INC-9999", "INC-204", "sev", "1", "", "INC-2041 and INC-2042"]) {
      expect(checkAnswer("acknowledge", item, data).ok).toBe(false);
    }
    expect(checkAnswer("acknowledge", 1, data).ok).toBe(false);
    expect(checkAnswer("acknowledge", { id: "INC-2041" }, data).ok).toBe(false);
  });

  it("takes only a short plain name as its action", () => {
    for (const action of ["Acknowledge", "delete everything", "", "a".repeat(41), "1st", 7, null]) {
      expect(checkAnswer(action, undefined, data).ok).toBe(false);
    }
    expect(checkAnswer(`a${"b".repeat(39)}`, undefined, data).ok).toBe(true);
  });

  it("refuses an item that could read differently from what it is", () => {
    // Each is in the data, so only its characters refuse it.
    for (const item of ["INC-1\nand more", "INC-1‮", "INC​-1", "INC-1 "]) {
      expect(checkAnswer("acknowledge", item, { id: item }).ok).toBe(false);
    }
  });

  it("counts an item's length in characters, as the hub does", () => {
    const full = "🙂".repeat(MAX_ITEM);
    expect(full.length).toBe(MAX_ITEM * 2); // what String.length would have counted
    expect(checkAnswer("acknowledge", full, { id: full }).ok).toBe(true);
    const over = "🙂".repeat(MAX_ITEM + 1);
    expect(checkAnswer("acknowledge", over, { id: over }).ok).toBe(false);
    expect(length("日本語🙂")).toBe(4);
  });

  it("is written the same in the dialog and the chat", () => {
    expect(answerText("acknowledge", "INC-2041")).toBe("acknowledge · INC-2041");
    expect(answerText("refresh")).toBe("refresh");
  });
});
