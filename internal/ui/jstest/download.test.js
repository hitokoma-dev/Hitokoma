import { describe, it } from "node:test";
import { downloads, rowLists, slug, toCSV } from "../static/js/download.js";
import { expect } from "./expect.js";

// Noon UTC is the same date in every time zone the tests might run in.
const asOf = "2026-11-16T12:00:00Z";

describe("rowLists", () => {
  it("finds each array of objects at the top of the data", () => {
    const data = {
      incidents: [{ title: "Checkout errors" }],
      teams: ["Platform"], // not rows
      none: [], // nothing to download
      summary: { open: 4 },
    };
    expect(rowLists(data).map((l) => l.key)).toEqual(["incidents"]);
  });

  it("takes the data itself when it's the list", () => {
    expect(rowLists([{ n: 1 }, { n: 2 }])).toEqual([{ key: "", rows: [{ n: 1 }, { n: 2 }] }]);
  });

  it("finds nothing in data without rows", () => {
    for (const data of [null, 7, "text", [1, 2], [{ n: 1 }, null], { n: 7 }]) {
      expect(rowLists(data), JSON.stringify(data)).toEqual([]);
    }
  });
});

describe("toCSV", () => {
  it("writes a header of every key in the order first seen, with CRLF and a BOM", () => {
    const csv = toCSV([{ title: "Search lag" }, { severity: "SEV3", title: "Email delays" }]);
    expect(csv).toBe("\uFEFFtitle,severity\r\nSearch lag,\r\nEmail delays,SEV3\r\n");
  });

  it("quotes fields with commas, quotes or line breaks", () => {
    const csv = toCSV([{ title: 'Slow logins, EU "auth"', note: "line one\nline two" }]);
    expect(csv.split("\r\n")[1]).toBe('"Slow logins, EU ""auth""","line one\nline two"');
  });

  it("writes numbers and true/false as they are, empty for null, nested values as JSON", () => {
    const csv = toCSV([{ n: 42, ok: true, gone: null, links: [{ url: "https://a.example" }] }]);
    expect(csv.split("\r\n")[1]).toBe('42,true,,"[{""url"":""https://a.example""}]"');
  });

  it("guards text a spreadsheet would run as a formula, but not real numbers", () => {
    const rows = [
      { v: "=1+1" },
      { v: "+1" },
      { v: "-1" },
      { v: "@SUM(A1)" },
      { v: "\tx" },
      { v: -5 },
    ];
    expect(toCSV(rows).split("\r\n").slice(1, 7)).toEqual([
      "'=1+1",
      "'+1",
      "'-1",
      "'@SUM(A1)",
      "'\tx",
      "-5",
    ]);
  });

  it("guards the header too", () => {
    expect(toCSV([{ "=cmd": 1 }]).split("\r\n")[0]).toBe("\uFEFF'=cmd");
  });
});

describe("downloads", () => {
  it("offers one CSV for one list, then the JSON, named after the page and its date", () => {
    const data = { incidents: [{ title: "Checkout errors" }, { title: "Search lag" }] };
    const files = downloads(data, "Open incidents", asOf);
    expect(files.map((f) => [f.name, f.about])).toEqual([
      ["open-incidents-2026-11-16.csv", "2 rows, for spreadsheets"],
      ["open-incidents-2026-11-16.json", "Everything the agent sent"],
    ]);
    expect(JSON.parse(files[1].text())).toEqual(data);
  });

  it("names each CSV by its key when there are several lists", () => {
    const data = { "By channel": [{ n: 1 }], weekly: [{ n: 2 }] };
    expect(downloads(data, "Signups", asOf).map((f) => f.name)).toEqual([
      "signups-by-channel-2026-11-16.csv",
      "signups-weekly-2026-11-16.csv",
      "signups-2026-11-16.json",
    ]);
  });

  it("offers only the JSON when there are no rows, and leaves out a missing date", () => {
    expect(downloads({ n: 7 }, "Signups").map((f) => f.name)).toEqual(["signups.json"]);
  });

  it("says 1 row, not 1 rows", () => {
    expect(downloads([{ n: 1 }], "Signups", asOf)[0].about).toBe("1 row, for spreadsheets");
  });
});

describe("slug", () => {
  it("keeps letters and digits, drops accents, and falls back when nothing is left", () => {
    expect(slug("Café signups: week 46!", "page")).toBe("cafe-signups-week-46");
    expect(slug("—", "page")).toBe("page");
    expect(slug("x".repeat(80), "page")).toHaveLength(60);
  });
});

describe("a list too wide for a spreadsheet", () => {
  it("is offered in the JSON file only", async () => {
    const { MAX_CSV_CELLS } = await import("../static/js/download.js");
    // Each row has a key of its own, so the table would be as wide as it is long.
    const side = Math.ceil(Math.sqrt(MAX_CSV_CELLS)) + 1;
    const rows = Array.from({ length: side }, (_, i) => ({ [`k${i}`]: i }));
    const files = downloads({ rows, small: [{ a: 1 }] }, "Wide");
    expect(files.map((f) => f.name)).toEqual(["wide.csv", "wide.json"]);
    expect(files[0].about).toBe("1 row, for spreadsheets");
  });
});
