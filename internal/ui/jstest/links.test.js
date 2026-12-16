import { describe, it } from "node:test";
import { checkLink, MAX_LINK } from "../static/js/links.js";
import { expect } from "./expect.js";

const ticket = "https://tickets.example.com/INC-2041?tab=history#note-3";
const data = {
  incidents: [
    { title: "Checkout errors", ticket_url: ticket },
    { title: "Search lag", notes: ["see https://tickets.example.com/INC-2044 for details"] },
  ],
  "https://keys.example.com/": "a key, not a value",
};

describe("checkLink", () => {
  it("opens a whole value from the data, query and fragment included", () => {
    expect(checkLink(ticket, data)).toEqual({ ok: true, url: ticket, site: "tickets.example.com" });
  });

  it("refuses anything that isn't exactly a value from the data", () => {
    for (const url of [
      "https://tickets.example.com/INC-2041", // a shortened piece of a value
      "https://tickets.example.com/INC-2041?tab=history", // without its fragment
      `${ticket}&leak=secret`, // with something added
      "https://tickets.example.com/INC-2044", // inside a longer text
      "https://keys.example.com/", // only a key
      "https://elsewhere.example.com/", // not in the data at all
    ]) {
      expect(checkLink(url, data).ok, url).toBe(false);
    }
  });

  it("refuses addresses that aren't plain https", () => {
    const cases = [
      "http://tickets.example.com/INC-1",
      "HTTPS://tickets.example.com/INC-1",
      "javascript:alert(1)",
      "https://user:pass@tickets.example.com/INC-1",
      "https://tickets.example.com\\@evil.example/",
      "https://tickets.example.com/ INC-1",
      "https://tickets.example.com/\u0000INC-1",
      `https://tickets.example.com/${"a".repeat(MAX_LINK)}`,
      "",
      42,
    ];
    for (const url of cases) {
      // Each is in the data, so only the address itself can be why it's refused.
      expect(checkLink(url, { url }).ok, String(url)).toBe(false);
    }
  });

  it("names an international site in punycode", () => {
    const url = "https://bücher.example/INC-1";
    expect(checkLink(url, { url })).toEqual({ ok: true, url, site: "xn--bcher-kva.example" });
  });
});
