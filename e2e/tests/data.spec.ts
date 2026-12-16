// A page after it's made, as its owner sees it: the agent's runs send data, the agent edits
// the layout, and the owner downloads the data or deletes the page. The agent's part goes
// through the HTTP API with the hub's key (./api.ts), as its code would. Every test makes
// pages of its own.
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { hubURL } from "../hub";
import { createPage, getPage, pushData, updatePage } from "./api";
import { attack, createPage as createFrom, open, token, WAIT_MS } from "./escape-helpers";
import { nobody, openLink, share } from "./share-helpers";

test.describe.configure({ mode: "parallel" });

// The hub's bar writes times in the reader's own time zone. The tests read them in one
// zone that isn't UTC, so a time written in the hub's zone would fail.
const zone = "America/New_York";
test.use({ locale: "en-US", timezoneId: zone });

/** A time as the bar writes it for this reader, such as "Nov 16, 4:00 AM". */
const shown = (iso: string) =>
  new Date(iso).toLocaleString("en-US", {
    timeZone: zone,
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });

/** A time this many minutes from now (before, when negative), as an agent would send it. */
const minutesFromNow = (n: number) => new Date(Date.now() + n * 60_000).toISOString();

/** A name or title no other page has: the hub refuses a name twice. */
const unique = (base: string) => `${base}-${randomUUID().slice(0, 8)}`;

const schema = { type: "object", properties: { n: { type: "number" } }, required: ["n"] };
const source = `import { usePageData } from "hitokoma";

export default function Page() {
  const data = usePageData<{ n: number }>();
  return <main className="p-6"><p className="text-3xl">Signups: {data.n}</p></main>;
}
`;
const asOf = "2026-11-16T09:00:00Z";

/** Makes the signups page, as an agent would, and returns its name. Its sample says 1. */
async function signupsPage(title = "Signups"): Promise<string> {
  const name = unique("signups");
  await createPage({ name, title, source, data_schema: schema, sample_data: { n: 1 } });
  return name;
}

/** Sends a run's data and checks the hub took it. */
async function sent(name: string, push: Parameters<typeof pushData>[1]) {
  const res = await pushData(name, push);
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  return res.body;
}

type Marked = { sameTab?: boolean };

/**
 * Marks the tab and the sealed frame's element, and returns a check of both marks: a
 * reload loses the tab's, and a frame made anew has lost the frame's.
 */
async function mark(page: Page) {
  await page.evaluate(() => {
    (window as unknown as Marked).sameTab = true;
    document.querySelector("iframe")?.setAttribute("data-first", "");
  });
  return () =>
    page.evaluate(() => ({
      sameTab: (window as unknown as Marked).sameTab === true,
      sameFrame: document.querySelector("iframe")?.hasAttribute("data-first") ?? false,
    }));
}

/**
 * Holds back the hub's answer to one fetch of what the page shows: the tab's next, from
 * the moment `from` allows. The answer is read at once, as the hub gives it then; `held`
 * resolves when it has been, with the function that lets the tab have it at last.
 */
async function holdAnswer(page: Page, name: string, from: () => boolean = () => true) {
  let hold = true;
  let read: (release: () => Promise<void>) => void = () => {};
  const held = new Promise<() => Promise<void>>((resolve) => {
    read = resolve;
  });
  await page.route(
    (url) => url.pathname === `/p/${name}/data`,
    async (route) => {
      if (!hold || !from()) return route.continue();
      hold = false;
      const response = await route.fetch();
      read(() => route.fulfill({ response }));
    },
  );
  return { held };
}

test.describe("an agent's runs", () => {
  test("an open page keeps up: the first data and new data, with no reload", async ({ page }) => {
    const name = await signupsPage();
    // What the agent reads back: the page as it made it, and no data yet.
    const made = await getPage(name);
    expect(made.status).toBe(200);
    expect(made.body).toMatchObject({
      revision: 1,
      source,
      data_schema: schema,
      sample_data: { n: 1 },
      shows_sample: true,
    });
    expect(made.body.data).toBeUndefined();

    const frame = page.frameLocator("iframe");
    // The tab hears of changes on one stream of events, which it opens with the page.
    const stream = page.waitForRequest((r) => new URL(r.url()).pathname === `/p/${name}/events`);
    await page.goto(`/p/${name}`);
    expect((await stream).resourceType()).toBe("eventsource");
    // Nothing has been sent: the page shows its sample, and the hub says so.
    await expect(frame.getByText("Signups: 1")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toHaveCount(0);
    const marks = await mark(page);

    const friday = "2026-11-13T09:00:00Z";
    const first = await sent(name, { data: { n: 3 }, data_as_of: friday, change_note: "Friday." });
    expect(first).toMatchObject({
      name,
      page_url: `${hubURL}/p/${name}`,
      freshness: { data_as_of: friday, run_status: "complete", change_note: "Friday." },
    });
    await expect(frame.getByText("Signups: 3")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(friday)}`);
    await expect(page.getByText("“Friday.”")).toBeVisible();

    // Monday's run: the same address, and the open tab moves on.
    await sent(name, { data: { n: 4 }, data_as_of: asOf, change_note: "Monday." });
    await expect(frame.getByText("Signups: 4")).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(asOf)}`);
    await expect(page.getByText("“Monday.”")).toBeVisible();
    await expect(page.getByText("“Friday.”")).toHaveCount(0);
    // The same tab, and the same frame: new data is handed to the frame that's there.
    expect(await marks()).toEqual({ sameTab: true, sameFrame: true });

    // The agent reads back what the page shows.
    const got = await getPage(name);
    expect(got.body).toMatchObject({ shows_sample: false, data: { n: 4 }, data_as_of: asOf });
  });

  // The tab fetches what it shows each time the hub says the page changed, and on a slow
  // connection an answer can be overtaken by the answer to a later fetch. Here one answer
  // is read while it's still the newest, then held back until the next run's data is in.
  test("a page made with its data shows it at once: to its owner, on the home screen and at its share link", async ({
    page,
    browser,
  }) => {
    const headed = `import { usePageData } from "hitokoma";

export default function Page() {
  const data = usePageData<{ headline: string; n: number }>();
  return <main className="p-6"><p className="text-3xl">Signups: {data.n}</p><p>{data.headline}</p></main>;
}
`;
    const shape = {
      type: "object",
      properties: { headline: { type: "string" }, n: { type: "number" } },
      required: ["headline", "n"],
    };
    const real = { headline: "57 real signups this week", n: 57 };
    const made = { headline: "A made-up headline", n: 1 };

    // A sample and data with different headlines, in one request and with no push after
    // it: only the data's may show anywhere.
    const title = unique("Made with data");
    const name = unique("with-data");
    await createPage({
      name,
      title,
      source: headed,
      data_schema: shape,
      sample_data: made,
      data: real,
      data_as_of: asOf,
    });
    expect((await getPage(name)).body).toMatchObject({
      revision: 1,
      shows_sample: false,
      data: real,
      data_as_of: asOf,
      sample_data: made,
    });

    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 57")).toBeVisible();
    await expect(frame.getByText(real.headline)).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(asOf)}`);

    await page.goto("/");
    const card = page.getByRole("link", { name: new RegExp(title) });
    await expect(card).toContainText(real.headline);
    await expect(card).not.toContainText(made.headline);

    // A visitor with the link sees the data too, and is never told to wait for it.
    const context = await browser.newContext({ storageState: nobody });
    const visitor = await context.newPage();
    await openLink(visitor, await share(name));
    await expect(visitor.frameLocator("iframe").getByText("Signups: 57")).toBeVisible();
    await expect(visitor.getByText(/Waiting for the first data/)).toHaveCount(0);
    await context.close();

    // Data alone: the hub keeps it as the page's sample too.
    const alone = unique("data-alone");
    await createPage({
      name: alone,
      title: unique("Data alone"),
      source: headed,
      data_schema: shape,
      data: real,
      data_as_of: "now",
    });
    expect((await getPage(alone)).body).toMatchObject({
      shows_sample: false,
      data: real,
      sample_data: real,
    });
    await page.goto(`/p/${alone}`);
    await expect(frame.getByText("Signups: 57")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();

    // The control: the same page with the sample alone shows the sample, and says so.
    const sampled = unique("sample-alone");
    await createPage({
      name: sampled,
      title: unique("Sample alone"),
      source: headed,
      data_schema: shape,
      sample_data: made,
    });
    await page.goto(`/p/${sampled}`);
    await expect(frame.getByText("Signups: 1")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
  });

  test("an answer that arrives late doesn't put older data over newer", async ({ page }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 1 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 1")).toBeVisible();

    const { held } = await holdAnswer(page, name);
    await sent(name, { data: { n: 2 }, data_as_of: asOf });
    const release = await held;
    await sent(name, { data: { n: 3 }, data_as_of: asOf });
    // Time for the tab to fetch again and be answered, if it doesn't wait for the answer
    // it's owed. Then the held one arrives.
    await page.waitForTimeout(WAIT_MS);
    await release();

    // Whichever order the answers came in, the tab ends on the newest data and stays there.
    await expect(frame.getByText("Signups: 3")).toBeVisible();
    await page.waitForTimeout(WAIT_MS);
    await expect(frame.getByText("Signups: 3")).toBeVisible();
    expect((await getPage(name)).body.data).toEqual({ n: 3 });
  });

  // The same, for the fetch the tab makes when a new frame says it's ready: a run's data
  // lands while that answer, read before it, is still on its way.
  test("data sent while a new frame's own fetch is on its way still shows", async ({ page }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 1 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");

    // Once the frame has been asked for, the tab's next fetch answers its "ready".
    let frameAsked = false;
    await page.route(
      (url) => url.pathname === `/frame/p/${name}`,
      (route) => {
        frameAsked = true;
        return route.continue();
      },
    );
    const { held } = await holdAnswer(page, name, () => frameAsked);
    await page.goto(`/p/${name}`);
    const release = await held;
    await sent(name, { data: { n: 2 }, data_as_of: asOf });
    // Time for the tab to hear of the new data. Then the held answer arrives.
    await page.waitForTimeout(WAIT_MS);
    await release();

    await expect(frame.getByText("Signups: 2")).toBeVisible();
    await page.waitForTimeout(WAIT_MS);
    await expect(frame.getByText("Signups: 2")).toBeVisible();
  });

  test("data that doesn't match the shape is refused with the reasons, and the page keeps its last good data", async ({
    page,
  }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 7 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();

    const later = "2026-11-17T09:00:00Z";
    const bad = await pushData(name, { data: { n: "seven" }, data_as_of: later });
    expect(bad.status).toBe(422);
    expect(bad.body.error).toContain("doesn't match the page's data shape");
    // One reason, naming the field and what was wrong with it.
    expect(bad.body.reasons).toEqual([expect.stringMatching(/^n: .*"string".*"number"/)]);

    // A mistake in the request itself is a 400, with no reasons: data with no time.
    const undated = await pushData(name, { data: { n: 8 } });
    expect(undated.status).toBe(400);
    expect(undated.body.error).toContain("data_as_of is required");
    expect(undated.body.reasons).toBeUndefined();

    // Neither changed what the agent reads back, or what the owner sees.
    expect((await getPage(name)).body).toMatchObject({ data: { n: 7 }, data_as_of: asOf });
    await page.reload();
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(asOf)}`);
  });

  test("a failed run keeps the data and says so", async ({ page }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 7 }, data_as_of: asOf, change_note: "First run." });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toBeVisible();

    const failed = await sent(name, { run_status: "failed", change_note: "The site was down." });
    expect(failed.freshness).toMatchObject({ run_status: "failed", data_as_of: asOf });
    // In the open tab: the hub's bar says the run failed and when the data is from, and
    // the page still shows it.
    const said = `Last run failed just now · showing data as of ${shown(asOf)}`;
    await expect(page.getByText(/^Last run failed /)).toHaveText(said);
    await expect(page.getByText(/^Data as of /)).toHaveCount(0);
    await expect(page.getByText("“The site was down.”")).toBeVisible();
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    expect((await getPage(name)).body).toMatchObject({ data: { n: 7 }, data_as_of: asOf });

    // A failed run sends no data: one that does is a mistake, and changes nothing.
    const both = await pushData(name, { run_status: "failed", data: { n: 8 } });
    expect(both.status).toBe(400);
    expect(both.body.error).toContain("a failed run sends no data");

    // A tab opened now says the same.
    await page.reload();
    await expect(page.getByText(/^Last run failed /)).toHaveText(said);
    await expect(frame.getByText("Signups: 7")).toBeVisible();

    // The next good run puts it right.
    await sent(name, { data: { n: 8 }, data_as_of: "2026-11-17T09:00:00Z" });
    await expect(frame.getByText("Signups: 8")).toBeVisible();
    await expect(page.getByText(/^Last run failed /)).toHaveCount(0);
    await expect(page.getByText(/^Data as of /)).toBeVisible();
  });

  test("a first run that fails leaves the sample, and says so", async ({ page }) => {
    const name = await signupsPage();
    await sent(name, { run_status: "failed" });
    await page.goto(`/p/${name}`);
    await expect(page.frameLocator("iframe").getByText("Signups: 1")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    // There's no data to be "showing data as of".
    await expect(page.getByText(/^Last run failed /)).toHaveText("Last run failed just now");
    expect((await getPage(name)).body.shows_sample).toBe(true);
  });

  test("partial data shows, with a warning", async ({ page }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 7 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    await expect(page.getByText("Partial data", { exact: true })).toHaveCount(0);

    const partial = await sent(name, { data: { n: 9 }, data_as_of: asOf, run_status: "partial" });
    expect(partial.freshness?.run_status).toBe("partial");
    await expect(frame.getByText("Signups: 9")).toBeVisible();
    await expect(page.getByText("Partial data", { exact: true })).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(asOf)}`);

    // A complete run takes the warning away.
    await sent(name, { data: { n: 10 }, data_as_of: asOf });
    await expect(frame.getByText("Signups: 10")).toBeVisible();
    await expect(page.getByText("Partial data", { exact: true })).toHaveCount(0);
  });

  test("a missed update shows as late, on the page and on the home screen", async ({ page }) => {
    const title = unique("Late");
    const name = await signupsPage(title);
    const frame = page.frameLocator("iframe");

    // Due next week: the bar says when.
    const nextWeek = minutesFromNow(7 * 24 * 60);
    await sent(name, { data: { n: 7 }, data_as_of: asOf, next_update_due: nextWeek });
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    await expect(page.getByText(/^Next update /)).toHaveText(`Next update ${shown(nextWeek)}`);

    // Five minutes past due isn't late: a run takes time.
    const justPast = minutesFromNow(-5);
    await sent(name, { data: { n: 8 }, data_as_of: asOf, next_update_due: justPast });
    await expect(frame.getByText("Signups: 8")).toBeVisible();
    await expect(page.getByText(/^Next update /)).toHaveText(`Next update ${shown(justPast)}`);
    await expect(page.getByText(/^Late: /)).toHaveCount(0);

    // An hour past is.
    await sent(name, { data: { n: 9 }, data_as_of: asOf, next_update_due: minutesFromNow(-60) });
    await expect(frame.getByText("Signups: 9")).toBeVisible();
    await expect(page.getByText(/^Late: /)).toHaveText("Late: the next update was due 1 hour ago");
    await expect(page.getByText(/^Next update /)).toHaveCount(0);

    await page.goto("/");
    await expect(page.getByRole("link", { name: new RegExp(title) })).toContainText(
      "late: due 1 hour ago",
    );
  });

  test("the change note is one line until it's asked for", async ({ page }) => {
    const name = await signupsPage();
    const text =
      "Checkout errors doubled after the 14:00 deploy. The queue is draining, and the fix is rolling out to every region now.";
    await sent(name, { data: { n: 7 }, data_as_of: asOf, change_note: text });
    await page.goto(`/p/${name}`);
    // The bar is written again each time the page fetches what it shows, the last time
    // when its frame is ready: wait for the frame, so the note below is the one that stays.
    await expect(page.frameLocator("iframe").getByText("Signups: 7")).toBeVisible();
    const note = page.getByRole("button", { name: `“${text}”` });
    const cutShort = () => note.evaluate((b) => b.scrollWidth > b.clientWidth);
    await expect(note).toHaveAttribute("aria-expanded", "false");
    await expect.poll(cutShort).toBe(true);

    await note.click();
    await expect(note).toHaveAttribute("aria-expanded", "true");
    await expect.poll(cutShort).toBe(false);

    await note.click();
    await expect(note).toHaveAttribute("aria-expanded", "false");
    await expect.poll(cutShort).toBe(true);
  });
});

test.describe("an agent's edits", () => {
  const replacement = { old: "Signups: {data.n}", new: "This week: {data.n} signups" };

  test("an edit by exact replacement changes an open page in place, and its next push reaches the new frame", async ({
    page,
  }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 4 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 4")).toBeVisible();
    const marks = await mark(page);

    const edited = await updatePage(name, { base_revision: 1, edits: [replacement] });
    expect(edited.status).toBe(200);
    expect(edited.body.revision).toBe(2);
    // The new layout with the page's data, not the old one.
    await expect(frame.getByText("This week: 4 signups")).toBeVisible();
    await expect(frame.getByText("Signups: 4")).toHaveCount(0);
    // The same tab, and a frame made anew for the new layout.
    expect(await marks()).toEqual({ sameTab: true, sameFrame: false });
    await expect(page.locator("iframe")).toHaveAttribute("src", /[?&]r=2(&|$)/);

    // The source the agent reads back is the old one with that one piece replaced.
    const got = await getPage(name);
    expect(got.body.revision).toBe(2);
    expect(got.body.source).toBe(source.replace(replacement.old, replacement.new));

    // Its next push reaches the new frame.
    await sent(name, { data: { n: 5 }, data_as_of: asOf });
    await expect(frame.getByText("This week: 5 signups")).toBeVisible();
    expect((await marks()).sameTab).toBe(true);

    // Text that isn't in the source any more can't be replaced, and the hub says which edit.
    const missing = await updatePage(name, { base_revision: 2, edits: [replacement] });
    expect(missing.status).toBe(400);
    expect(missing.body.error).toMatch(/^edit 1: its old text isn't in revision 2's source/);
  });

  test("an edit built on a stale revision is refused", async ({ page }) => {
    const name = await signupsPage();
    const first = await updatePage(name, { base_revision: 1, title: "Signups this week" });
    expect(first.status).toBe(200);
    expect(first.body).toMatchObject({ revision: 2, title: "Signups this week" });

    // Another edit, built on the page as it was before that one.
    const stale = await updatePage(name, { base_revision: 1, edits: [replacement] });
    expect(stale.status).toBe(400);
    expect(stale.body.error).toContain("revision 2 is the page's, not 1");
    // And one that names no revision at all.
    const unnamed = await updatePage(name, { edits: [replacement] });
    expect(unnamed.status).toBe(400);
    expect(unnamed.body.error).toContain("base_revision is required");

    // Nothing was overwritten: the first edit stands, and the source is untouched.
    expect((await getPage(name)).body).toMatchObject({
      revision: 2,
      title: "Signups this week",
      source,
    });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(page.getByRole("heading", { name: "Signups this week" })).toBeVisible();
    await expect(frame.getByText("Signups: 1")).toBeVisible();

    // Made again on the revision the page has, the same edit goes through.
    const again = await updatePage(name, { base_revision: 2, edits: [replacement] });
    expect(again.status).toBe(200);
    expect(again.body.revision).toBe(3);
    await expect(frame.getByText("This week: 1 signups")).toBeVisible();
  });

  // A new layout that reads its number from another field: the page's data, { n }, no
  // longer fits its data shape.
  const weekly = {
    source: source
      .replaceAll("n: number", "weekly: number")
      .replace("Signups: {data.n}", "This week: {data.weekly}"),
    data_schema: {
      type: "object",
      properties: { weekly: { type: "number" } },
      required: ["weekly"],
    },
    sample_data: { weekly: 3 },
  };

  test("a new data shape that would orphan the data is refused, and goes through with data in the new shape", async ({
    page,
  }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 7 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    const marks = await mark(page);

    const refused = await updatePage(name, { base_revision: 1, ...weekly });
    expect(refused.status).toBe(400);
    expect(refused.body.error).toContain("the page's current data no longer fits");
    // It says both ways out.
    expect(refused.body.error).toContain("as data, with data_as_of");
    expect(refused.body.error).toContain("clear_data: true");
    // Data that doesn't fit the new shape either is no way out.
    const unfit = await updatePage(name, {
      base_revision: 1,
      ...weekly,
      data: { weekly: "twelve" },
      data_as_of: asOf,
    });
    expect(unfit.status).toBe(400);
    expect(unfit.body.error).toContain("data doesn't match the new data_schema");
    // Nothing changed, for the agent or in the open tab.
    expect((await getPage(name)).body).toMatchObject({ revision: 1, source, data: { n: 7 } });
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    expect(await marks()).toEqual({ sameTab: true, sameFrame: true });

    // With data in the new shape, the layout and the data change together.
    const later = "2026-11-17T09:00:00Z";
    const went = await updatePage(name, {
      base_revision: 1,
      ...weekly,
      data: { weekly: 12 },
      data_as_of: later,
    });
    expect(went.status).toBe(200);
    expect(went.body).toMatchObject({ revision: 2, shows_sample: false });
    // The open tab shows the new layout with the new data at once: never the sample.
    await expect(frame.getByText("This week: 12")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    await expect(page.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(later)}`);
    await expect(frame.getByText("This page failed to render")).toHaveCount(0);
    expect(await marks()).toEqual({ sameTab: true, sameFrame: false });
    expect((await getPage(name)).body).toMatchObject({ data: { weekly: 12 }, data_as_of: later });
  });

  test("a new data shape with clear_data shows the sample again, with its chip", async ({
    page,
  }) => {
    const name = await signupsPage();
    await sent(name, { data: { n: 7 }, data_as_of: asOf });
    const frame = page.frameLocator("iframe");
    await page.goto(`/p/${name}`);
    await expect(frame.getByText("Signups: 7")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    const marks = await mark(page);

    const cleared = await updatePage(name, { base_revision: 1, ...weekly, clear_data: true });
    expect(cleared.status).toBe(200);
    expect(cleared.body).toMatchObject({ revision: 2, shows_sample: true });
    // The owner sees the new layout on its sample, marked as one, in the open tab.
    await expect(frame.getByText("This week: 3")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    await expect(page.getByText(/^Data as of /)).toHaveCount(0);
    await expect(frame.getByText("This page failed to render")).toHaveCount(0);
    expect((await marks()).sameTab).toBe(true);
    // The agent reads no data back.
    const got = await getPage(name);
    expect(got.body.shows_sample).toBe(true);
    expect(got.body.data).toBeUndefined();

    // Data in the old shape is refused now, and data in the new one shows at once.
    const old = await pushData(name, { data: { n: 8 }, data_as_of: asOf });
    expect(old.status).toBe(422);
    await sent(name, { data: { weekly: 20 }, data_as_of: asOf });
    await expect(frame.getByText("This week: 20")).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
  });

  // Each layout here reads one list, under a key of its own, and nothing else. Handed
  // data in another layout's shape, it throws and the frame says the page failed; and
  // before it reads anything, it tells the test what it was handed.
  const listKey = (i: number) => ["items", "rows", "cells", "bars"][i % 4];
  const listSchema = (i: number) => ({
    type: "object",
    properties: {
      [listKey(i)]: {
        type: "array",
        items: { type: "object", properties: { n: { type: "number" } }, required: ["n"] },
      },
    },
    required: [listKey(i)],
    additionalProperties: false,
  });
  /** The numbers sent with layout i: i + 1 of them, and no two layouts share one. */
  const listNumbers = (i: number) => Array.from({ length: i + 1 }, (_, j) => i * 100 + j);
  const listData = (i: number) => ({ [listKey(i)]: listNumbers(i).map((n) => ({ n })) });
  /** What layout i shows of its own data, such as "layout 2: 3 cells, 200+201+202". */
  const listText = (i: number) =>
    `layout ${i}: ${i + 1} ${listKey(i)}, ${listNumbers(i).join("+")}`;
  const listSource = (i: number) => `import { usePageData } from "hitokoma";

export default function Page() {
  const data = usePageData<Record<string, { n: number }[]>>();
  window.parent.postMessage(
    { jsonrpc: "2.0", method: "test/render", params: { layout: ${i}, got: JSON.stringify(data) } },
    "*",
  );
  const list = data.${listKey(i)};
  return (
    <main className="p-6">
      <p>layout ${i}: {list.length} ${listKey(i)}, {list.map((r) => r.n).join("+")}</p>
    </main>
  );
}
`;

  type Renders = { __renders: { layout: number; got: string }[] };

  test("an edit that changes the layout and the data together never shows one with the other's", async ({
    page,
  }) => {
    // Every render of every frame this tab makes, from the start.
    await page.addInitScript(() => {
      if (window.top !== window) return;
      const w = window as unknown as Renders;
      w.__renders = [];
      window.addEventListener("message", (e) => {
        if (e.data?.method === "test/render") w.__renders.push(e.data.params);
      });
    });
    const name = unique("lists");
    // The page starts as layout 0, revision 1. Each edit after is the next layout whole:
    // its code, its data shape and data in that shape, in one call.
    await createPage({
      name,
      title: "Lists",
      source: listSource(0),
      data_schema: listSchema(0),
      sample_data: { [listKey(0)]: [] },
    });
    await sent(name, { data: listData(0), data_as_of: asOf });
    const edit = async (i: number) => {
      const res = await updatePage(name, {
        base_revision: i,
        source: listSource(i),
        data_schema: listSchema(i),
        // An empty sample: if the tab were ever shown it, the checks below would say so.
        sample_data: { [listKey(i)]: [] },
        data: listData(i),
        data_as_of: asOf,
      });
      expect(res.status, JSON.stringify(res.body)).toBe(200);
      expect(res.body.revision).toBe(i + 1);
    };
    /**
     * Waits for the tab to show layout i with its own data, then checks everything it has
     * shown so far: no failure, every render a layout handed the data sent with it, and
     * never an older layout after a newer one. Returns the layouts rendered, in order.
     */
    const shows = async (i: number) => {
      const frame = page.frameLocator("iframe");
      await expect(frame.getByText(listText(i))).toBeVisible({ timeout: 15_000 });
      await expect(frame.getByText("This page failed to render")).toHaveCount(0);
      await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
      const renders = await page.evaluate(() => (window as unknown as Renders).__renders);
      expect(renders.filter((r) => r.got !== JSON.stringify(listData(r.layout)))).toEqual([]);
      const order = renders.map((r) => r.layout);
      expect(order).toEqual([...order].sort((a, b) => a - b));
      expect(order.at(-1)).toBe(i);
      return order;
    };

    await page.goto(`/p/${name}`);
    await shows(0);
    const marks = await mark(page);

    await test.step("one edit at a time", async () => {
      for (const i of [1, 2, 3]) {
        await edit(i);
        await shows(i);
      }
    });

    await test.step("edits with no pause between them", async () => {
      for (const i of [4, 5, 6]) await edit(i);
      await shows(6);
    });

    // The two moments an edit could slip between what the tab does. Holding the tab's
    // request back while the edit is made puts it exactly there.
    const isFrame = (url: URL) => url.pathname === `/frame/p/${name}`;
    const isData = (url: URL) => url.pathname === `/p/${name}/data`;

    await test.step("an edit lands after the tab read the page, before it asks for the frame", async () => {
      let landing: (() => Promise<void>) | null = () => edit(8);
      await page.route(isFrame, async (route) => {
        const land = landing;
        landing = null;
        await land?.();
        await route.continue();
      });
      await edit(7);
      // Layout 7's frame was asked for when layout 8 was already the page's: it never ran.
      expect(await shows(8)).not.toContain(7);
      await page.unroute(isFrame);
    });

    await test.step("an edit lands after the frame is ready, before the tab fetches its data", async () => {
      let landing: (() => Promise<void>) | null = () => edit(10);
      let frameAsked = false;
      // Layout 9 is revision 10: once its frame is asked for, the tab's next fetch of the
      // data is the one that answers the frame's "ready".
      await page.route(isFrame, async (route) => {
        if (new URL(route.request().url()).searchParams.get("r") === "10") frameAsked = true;
        await route.continue();
      });
      await page.route(isData, async (route) => {
        const land = frameAsked ? landing : null;
        if (land) landing = null;
        await land?.();
        await route.continue();
      });
      await edit(9);
      // Layout 9's frame loaded, and was handed nothing: by then the data was layout 10's.
      const order = await shows(10);
      expect(order).not.toContain(9);
      test.info().annotations.push({ type: "layouts rendered", description: order.join(" ") });
      await page.unroute(isFrame);
      await page.unroute(isData);
    });
    expect((await marks()).sameTab).toBe(true);

    // The control: the test itself hands the frame another layout's data, as the hub's
    // page would, and both checks above see it.
    await test.step("the control: a layout handed another's data fails, and the checks see it", async () => {
      await page.evaluate((data) => {
        document
          .querySelector("iframe")
          ?.contentWindow?.postMessage(
            { jsonrpc: "2.0", method: "ui/data", params: { data } },
            "*",
          );
      }, listData(9));
      await expect(
        page.frameLocator("iframe").getByText("This page failed to render"),
      ).toBeVisible();
      const renders = await page.evaluate(() => (window as unknown as Renders).__renders);
      expect(renders.at(-1)).toEqual({ layout: 10, got: JSON.stringify(listData(9)) });
    });
  });
});

const incidentsSource = `import { usePageData } from "hitokoma";

type Data = { headline: string; incidents: { title: string }[] };

export default function Page() {
  const { headline, incidents } = usePageData<Data>();
  return (
    <main className="p-6">
      <h1>{headline}</h1>
      <ul>{incidents.map((i) => <li key={i.title}>{i.title}</li>)}</ul>
    </main>
  );
}
`;

/** A page with two lists of rows in its data, and a headline that isn't one. */
async function incidentsPage(): Promise<string> {
  const name = unique("incidents");
  const rows = { type: "array", items: { type: "object" } };
  await createPage({
    name,
    title: "Open incidents",
    source: incidentsSource,
    data_schema: {
      type: "object",
      properties: { headline: { type: "string" }, incidents: rows, owners: rows },
      required: ["headline", "incidents", "owners"],
    },
    sample_data: {
      headline: "1 incident is open",
      incidents: [{ title: "Checkout errors" }],
      owners: [{ name: "Sam" }],
    },
  });
  return name;
}

/** Clicks a download button and returns the file the browser saved. */
async function saved(page: Page, button: Locator) {
  const [download] = await Promise.all([page.waitForEvent("download"), button.click()]);
  return { name: download.suggestedFilename(), bytes: readFileSync(await download.path()) };
}

test("the owner downloads the data as CSV and JSON", async ({ page }) => {
  const name = await incidentsPage();
  const frame = page.frameLocator("iframe");
  const dialog = page.getByRole("dialog", { name: "Download data" });
  const file = (name: string) => dialog.getByRole("button", { name: `Download ${name}` });

  // Before any data arrives, the download is the sample's and says so. Its files carry
  // no date.
  await page.goto(`/p/${name}`);
  await expect(frame.getByText("Checkout errors")).toBeVisible();
  await page.getByRole("button", { name: "Download data" }).click();
  await expect(dialog).toContainText("The sample this page shows until its agent sends data.");
  await expect(file("open-incidents-incidents.csv")).toBeVisible();
  await expect(file("open-incidents.json")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toBeHidden();

  // The keys are written in an order that isn't the alphabet's: the files must keep it.
  const data = {
    headline: "2 incidents are open",
    incidents: [
      {
        title: "Café checkout errors",
        change: -5,
        formula: "=1+1",
        owner: "@dana",
        links: [{ url: "https://tickets.example.com/INC-2041" }],
      },
      { title: 'Search lag, "again"', change: 2, note: "line one\nline two" },
    ],
    owners: [{ name: "Dana", phone: "+44 20 7946 0000" }],
  };
  // Noon UTC, so the file's date is the same in any time zone.
  const noon = "2026-11-16T12:00:00Z";
  await sent(name, { data, data_as_of: noon });
  await expect(frame.getByText("Café checkout errors")).toBeVisible();

  await page.getByRole("button", { name: "Download data" }).click();
  await expect(dialog).toContainText(`The data this page shows, as of ${shown(noon)}.`);
  // A CSV for each list of rows, and one JSON file with everything.
  await expect(dialog.getByRole("listitem")).toHaveText([
    /^open-incidents-incidents-2026-11-16\.csv\s*2 rows, for spreadsheets/,
    /^open-incidents-owners-2026-11-16\.csv\s*1 row, for spreadsheets/,
    /^open-incidents-2026-11-16\.json\s*Everything the agent sent/,
  ]);

  const incidents = await saved(page, file("open-incidents-incidents-2026-11-16.csv"));
  expect(incidents.name).toBe("open-incidents-incidents-2026-11-16.csv");
  expect([...incidents.bytes.subarray(0, 3)]).toEqual([0xef, 0xbb, 0xbf]); // UTF-8 BOM
  // CRLF between records; a line break inside a field stays as it was sent, in quotes.
  expect(incidents.bytes.toString("utf8").slice(1).split("\r\n")).toEqual([
    // The columns in the order the agent sent the keys, each where it was first seen.
    "title,change,formula,owner,links,note",
    // Text a spreadsheet would run as a formula gets an apostrophe; the number -5 doesn't.
    `Café checkout errors,-5,'=1+1,'@dana,"[{""url"":""https://tickets.example.com/INC-2041""}]",`,
    `"Search lag, ""again""",2,,,,"line one\nline two"`,
    "",
  ]);

  const owners = await saved(page, file("open-incidents-owners-2026-11-16.csv"));
  expect(owners.name).toBe("open-incidents-owners-2026-11-16.csv");
  expect([...owners.bytes.subarray(0, 3)]).toEqual([0xef, 0xbb, 0xbf]);
  expect(owners.bytes.toString("utf8").slice(1).split("\r\n")).toEqual([
    "name,phone",
    "Dana,'+44 20 7946 0000",
    "",
  ]);

  const json = await saved(page, file("open-incidents-2026-11-16.json"));
  expect(json.name).toBe("open-incidents-2026-11-16.json");
  const everything = JSON.parse(json.bytes.toString("utf8"));
  expect(everything).toEqual(data);
  // And with its keys in the order sent, which toEqual doesn't look at.
  expect(JSON.stringify(everything)).toBe(JSON.stringify(data));
});

// The hub's dialogs share their mechanics. What each must keep: Escape closes it, as a
// Cancel where there's something to refuse, the focus starts on the safe choice, and
// nothing is opened or deleted on the way out.
test.describe("Escape closes each dialog", () => {
  const SOURCE = "https://source.test/INC-2041";
  const linkData = { links: [{ label: "INC-2041", url: SOURCE }] };

  /** Records every request to the stand-in source site: nothing may open. */
  async function sources(page: Page) {
    const opened: string[] = [];
    await page.context().route("https://source.test/**", (route) => {
      opened.push(route.request().url());
      return route.fulfill({ status: 200, body: "source" });
    });
    return opened;
  }

  test("Escape closes the link dialog as Cancel, and the page goes quiet", async ({ page }) => {
    const opened = await sources(page);
    await page.goto(`/p/${await createFrom("links.tsx", linkData)}`);
    const link = page.frameLocator("iframe").getByRole("link", { name: "INC-2041" });
    await link.click();
    const dialog = page.getByRole("dialog", { name: "Open this link?" });
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // A Cancel quiets the page's requests for a while: asking again shows nothing.
    await link.click();
    await page.waitForTimeout(WAIT_MS);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(opened).toEqual([]);
  });

  test("Escape closes a refusal, which is no Cancel: the page's next request is shown", async ({
    page,
  }) => {
    const opened = await sources(page);
    await open(page, `/p/${await createFrom("links.tsx", linkData)}`);
    await attack(page, "built", token("built"));
    const refusal = page.getByRole("dialog", { name: "This link can't open" });
    await expect(refusal.getByRole("button", { name: "Close" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(refusal).toBeHidden();

    // There was nothing to say no to, so the page isn't quieted.
    await page.frameLocator("iframe").getByRole("link", { name: "INC-2041" }).click();
    await expect(page.getByRole("dialog", { name: "Open this link?" })).toBeVisible();
    expect(opened).toEqual([]);
  });

  test("Escape closes the download dialog", async ({ page }) => {
    const name = await incidentsPage();
    await page.goto(`/p/${name}`);
    await page.getByRole("button", { name: "Download data" }).click();
    const dialog = page.getByRole("dialog", { name: "Download data" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("button", { name: /^Download / }).first()).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    // It gave the one-dialog gate back: the next dialog opens.
    await page.getByRole("button", { name: "Download data" }).click();
    await expect(dialog).toBeVisible();
  });

  test("Escape closes the delete dialog, and nothing is deleted", async ({ page }) => {
    const title = unique("Kept");
    const name = await signupsPage(title);
    await page.goto(`/p/${name}`);
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: `Delete “${title}”?` });
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    expect(page.url()).toBe(`${hubURL}/p/${name}`);
    expect((await getPage(name)).status).toBe(200);
    await expect(page.frameLocator("iframe").getByText("Signups: 1")).toBeVisible();
  });
});

test("deleting a page asks first, then it's gone, and a tab left open on it says so", async ({
  page,
  context,
}) => {
  const title = unique("Deletable");
  const name = await signupsPage(title);
  await sent(name, { data: { n: 7 }, data_as_of: asOf });
  // A second tab, left open on the page.
  const other = await context.newPage();
  await other.goto(`/p/${name}`);
  await expect(other.frameLocator("iframe").getByText("Signups: 7")).toBeVisible();
  await page.goto(`/p/${name}`);
  await expect(page.frameLocator("iframe").getByText("Signups: 7")).toBeVisible();

  const remove = page.getByRole("button", { name: "Delete", exact: true });
  const dialog = page.getByRole("dialog", { name: `Delete “${title}”?` });
  await remove.click();
  await expect(dialog).toContainText("This can't be undone.");
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  // Cancel deletes nothing.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  expect((await getPage(name)).status).toBe(200);

  await remove.click();
  await dialog.getByRole("button", { name: "Delete this page" }).click();
  await expect(page).toHaveURL(`${hubURL}/`);
  await expect(page.getByRole("link", { name: new RegExp(title) })).toHaveCount(0);

  // The tab left open says so, and offers nothing more to do with the page.
  await other.bringToFront();
  await expect(other.getByText("This page was deleted.")).toBeVisible();
  await expect(other.locator("iframe")).toHaveCount(0);
  await expect(other.getByRole("button", { name: "Delete", exact: true })).toBeHidden();
  await expect(other.getByRole("button", { name: "Download data" })).toBeHidden();

  // Its link is gone for the owner, and its name for the agent.
  const res = await page.goto(`/p/${name}`);
  expect(res?.status()).toBe(404);
  await expect(page.getByRole("heading", { name: "Page not found" })).toBeVisible();
  expect((await getPage(name)).status).toBe(404);
  expect((await pushData(name, { data: { n: 8 }, data_as_of: asOf })).status).toBe(404);
});
