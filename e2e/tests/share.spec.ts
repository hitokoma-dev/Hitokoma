// Sharing a page by a link: what its owner does in the Share dialog, and what a visitor who
// was sent the link gets. A visitor's browser never signed in. All it has is the link,
// opened whole: the link's token is after the #, which a browser keeps to itself, and the
// link's own screen hands it to the hub for a cookie that opens that one page, read-only.
// What the sealed page can do or learn through a share link is in escape.spec.ts.
import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  test as base,
  expect,
  type Locator,
  type Page,
  type Request,
  type Response,
  type Route,
} from "@playwright/test";
import { attackerURL } from "../attacker";
import { hubPort, hubURL } from "../hub";
import { createPage, getPage, pushData, updatePage } from "./api";
import {
  deletePage,
  expectClosed,
  expectNoPage,
  linkOf,
  nobody,
  openLink,
  pageId,
  send,
  share,
  sharedChip,
  sharing,
  stopSharing,
  visit,
} from "./share-helpers";

// The owner is `page`, signed in as every test starts. `visitor` is a tab in a browser that
// never signed in and holds nothing: what someone who was sent a link has.
const test = base.extend<{ visitor: Page }>({
  visitor: async ({ browser }, use) => {
    const context = await browser.newContext({ storageState: nobody });
    await use(await context.newPage());
    await context.close();
  },
});

test.describe.configure({ mode: "parallel" });

// The hub's bar writes times in the reader's own time zone: one that isn't UTC.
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

/** A name or title no other page has: the hub refuses a name twice. */
const unique = (base: string) => `${base}-${randomUUID().slice(0, 8)}`;

const asOf = "2026-11-16T09:00:00Z";

// The page's sample says a number no test ever sends: seen anywhere by a visitor, in the
// page or in what their browser was sent, it's the sample.
const SAMPLE = 404404;
const schema = { type: "object", properties: { n: { type: "number" } }, required: ["n"] };
const source = `import { usePageData } from "hitokoma";
import { AnswerButton } from "hitokoma/blocks";

export default function Page() {
  const data = usePageData<{ n: number }>();
  return (
    <main className="p-6">
      <p className="text-3xl">Visits: {data.n}</p>
      <AnswerButton action="acknowledge">Acknowledge</AnswerButton>
    </main>
  );
}
`;

/** Makes the visits page, as an agent would, and returns its name. No data is sent. */
async function visitsPage(title = "Visits", name = unique("visits")): Promise<string> {
  await createPage({ name, title, source, data_schema: schema, sample_data: { n: SAMPLE } });
  return name;
}

/** The page's one line, in the sealed frame of this tab. */
const visits = (page: Page, n: number) =>
  page.frameLocator("iframe").getByText(`Visits: ${n}`, { exact: true });

/** Opens the owner's Share dialog from the page's bar. */
async function shareDialog(page: Page): Promise<Locator> {
  await page.getByRole("button", { name: "Share", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Share this page" });
  await expect(dialog).toBeVisible();
  return dialog;
}

/** The dialog's box for what visitors see of what the owner did on the page. */
const showBox = (dialog: Locator) =>
  dialog.getByRole("checkbox", {
    name: "Show what I've done on the page (picks, ticks, form entries)",
  });

/** The field the dialog shows the link in. */
const linkField = (dialog: Locator) => dialog.getByRole("textbox", { name: "This page's link" });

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
 * Asks the hub from this tab, as any script on the hub's own page could, with whatever
 * cookies this browser holds. Returns the status and the answer's text; a stream of events
 * is left unread.
 */
function ask(page: Page, path: string, post?: unknown) {
  return page.evaluate(
    async ([path, post]) => {
      const stop = new AbortController();
      const res = await fetch(path, {
        signal: stop.signal,
        method: post === undefined ? "GET" : "POST",
        headers: post === undefined ? {} : { "Content-Type": "application/json" },
        body: post === undefined ? undefined : JSON.stringify(post),
      });
      if (res.headers.get("Content-Type")?.startsWith("text/event-stream")) {
        stop.abort();
        return { status: res.status, body: "(a stream of events)" };
      }
      return { status: res.status, body: await res.text() };
    },
    [path, post] as const,
  );
}

/**
 * Points a frame on the hub's own page at an address, as the hub's page does with its
 * sealed frame, and returns the status the hub answered with. Nothing else can ask: the
 * hub serves a page's frame only to a frame on its own page.
 */
async function frameStatus(page: Page, address: string): Promise<number> {
  const url = new URL(address, hubURL).href;
  const response = page.waitForResponse((r) => r.url() === url);
  await page.evaluate((url) => {
    const frame = document.createElement("iframe");
    frame.id = "asked";
    frame.setAttribute("sandbox", "allow-scripts");
    frame.src = url;
    document.body.append(frame);
  }, url);
  const status = (await response).status();
  await page.evaluate(() => document.getElementById("asked")?.remove());
  return status;
}

/**
 * Holds back the hub's answers to this tab at one address, from now until the returned
 * function is called. The tab then misses whatever happens meanwhile, as one that was
 * hidden or on a slow connection would.
 */
async function hold(page: Page, path: string) {
  let release: () => void = () => {};
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route(
    (url) => url.pathname === path,
    async (route) => {
      await released;
      await route.continue();
    },
  );
  return release;
}

/**
 * Hides this tab, or shows it again, as far as the hub's page can tell. A browser run by
 * the tests keeps every tab visible, so the page is told what a real one would be.
 */
async function setHidden(page: Page, hidden: boolean) {
  await page.evaluate((hidden) => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => (hidden ? "hidden" : "visible"),
    });
    document.dispatchEvent(new Event("visibilitychange"));
  }, hidden);
}

/** Clicks a download button and returns the file the browser saved. */
async function saved(page: Page, button: Locator) {
  const [download] = await Promise.all([page.waitForEvent("download"), button.click()]);
  return { name: download.suggestedFilename(), bytes: readFileSync(await download.path()) };
}

test.describe("the owner shares a page", () => {
  test("from its dialog, and a browser that never signed in opens the link and keeps up", async ({
    page,
    context,
    visitor,
    browserName,
  }) => {
    const title = unique("Visits");
    const name = await visitsPage(title);
    await send(name, { n: 3 }, asOf);
    // The home screen marks the pages that are shared. This one isn't yet.
    const home = await context.newPage();
    const card = home.getByRole("link", { name: new RegExp(title) });
    await home.goto("/");
    await expect(card).toBeVisible();
    await expect(card).not.toContainText("shared");

    await page.goto(`/p/${name}`);
    await expect(visits(page, 3)).toBeVisible();
    const dialog = await shareDialog(page);
    await expect(dialog).toContainText(
      "Anyone with the link can open this page without signing in.",
    );
    await expect(dialog).toContainText("What they do on it stays on their screen and isn't kept");
    // What the owner did on the page is theirs unless they tick the box.
    await expect(showBox(dialog)).not.toBeChecked();
    await expect(dialog).toContainText("can download all of its data");
    // The hub under test answers at an address only this machine can open, and says so.
    await expect(dialog).toContainText("This hub's address is on this machine only");
    // Nothing is shared by opening the dialog.
    await expect(dialog.getByRole("button", { name: "Create link" })).toBeFocused();
    await expect(linkField(dialog)).toHaveCount(0);
    expect((await sharing(name)).body.shared).toBe(false);

    await dialog.getByRole("button", { name: "Create link" }).click();
    await expect(linkField(dialog)).toHaveAttribute("readonly");
    // The page's address under /s/, and a secret after the #.
    const link = linkOf(await linkField(dialog).inputValue(), name, await pageId(name));
    await expect(dialog.getByRole("button", { name: "Stop sharing" })).toBeVisible();
    await expect(dialog.getByRole("button", { name: "New link" })).toBeVisible();

    // Chromium asks before a page writes the clipboard; Firefox lets a click do it, and
    // lets nothing the tests can use read it back.
    if (browserName === "chromium") {
      await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    }
    await expect(dialog.getByRole("button", { name: "Copy link" })).toBeFocused();
    await dialog.getByRole("button", { name: "Copy link" }).click();
    await expect(dialog.getByRole("button", { name: "Copied" })).toBeVisible();
    if (browserName === "chromium") {
      expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(link.url);
    }

    // The dialog asks the hub each time it opens, and "Create link" made one link to keep.
    await dialog.getByRole("button", { name: "Close" }).click();
    await expect(dialog).toBeHidden();
    await expect(linkField(await shareDialog(page))).toHaveValue(link.url);
    await dialog.getByRole("button", { name: "Close" }).click();
    await home.reload();
    await expect(card).toContainText("shared");
    await home.close();

    // Someone who was sent the link: the address, whole, in a browser that never signed in.
    await visitor.goto(link.url);
    await expect(sharedChip(visitor)).toBeVisible();
    await expect(visitor.getByRole("heading", { name: title })).toBeVisible();
    await expect(visitor.getByText("Made by AI · e2e")).toBeVisible();
    await expect(visits(visitor, 3)).toBeVisible();
    await expect(visitor.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(asOf)}`);
    await expect(visitor.getByRole("button", { name: "Download data" })).toBeVisible();
    await expect(visitor).toHaveTitle(`${title} · Hitokoma`);
    // Its frame comes by the visitor's own route, named for this page and this layout.
    await expect(visitor.locator("iframe")).toHaveAttribute(
      "src",
      `/frame/s/${name}?g=${link.id}&r=1`,
    );
    const marks = await mark(visitor);

    // The agent's next run reaches the open tab, with no reload.
    const later = "2026-11-17T09:00:00Z";
    const pushed = await pushData(name, {
      data: { n: 4 },
      data_as_of: later,
      change_note: "Monday.",
    });
    expect(pushed.status).toBe(200);
    await expect(visits(visitor, 4)).toBeVisible();
    await expect(visitor.getByText(/^Data as of /)).toHaveText(`Data as of ${shown(later)}`);
    await expect(visitor.getByText("“Monday.”")).toBeVisible();
    expect(await marks()).toEqual({ sameTab: true, sameFrame: true });
    await expect(visits(page, 4)).toBeVisible();

    // So does an edit: a new layout, in a frame made anew, still the visitor's.
    const edited = await updatePage(name, {
      base_revision: 1,
      title: `${title}, weekly`,
      edits: [{ old: "Visits: {data.n}", new: "This week: {data.n}" }],
    });
    expect(edited.status).toBe(200);
    await expect(visitor.frameLocator("iframe").getByText("This week: 4")).toBeVisible();
    await expect(visitor.getByRole("heading", { name: `${title}, weekly` })).toBeVisible();
    await expect(visitor.locator("iframe")).toHaveAttribute(
      "src",
      `/frame/s/${name}?g=${link.id}&r=2`,
    );
    expect(await marks()).toEqual({ sameTab: true, sameFrame: false });
  });

  test("on a phone, Share waits under More, and a visitor's More holds the download alone", async ({
    page,
    visitor,
  }) => {
    const phone = { width: 390, height: 800 };
    const name = await visitsPage();
    await send(name, { n: 3 });
    await page.setViewportSize(phone);
    await page.goto(`/p/${name}`);
    await expect(visits(page, 3)).toBeVisible();
    await expect(page.getByRole("button", { name: "Share", exact: true })).toBeHidden();
    await page.getByRole("button", { name: "More", exact: true }).click();
    const dialog = await shareDialog(page);
    await dialog.getByRole("button", { name: "Create link" }).click();
    const link = await linkField(dialog).inputValue();
    // The link fits the screen, whole in its field.
    const width = await dialog.evaluate((d) => d.getBoundingClientRect().width);
    expect(width).toBeLessThanOrEqual(phone.width);

    await visitor.setViewportSize(phone);
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
    const download = visitor.getByRole("button", { name: "Download data" });
    await expect(download).toBeHidden();
    await visitor.getByRole("button", { name: "More", exact: true }).click();
    await expect(download).toBeVisible();
    await expect(visitor.getByRole("button", { name: "Share", exact: true })).toHaveCount(0);
    await expect(visitor.getByRole("button", { name: "Delete", exact: true })).toHaveCount(0);
  });

  test("before its data: the dialog says a visitor waits, and the visitor is never shown the sample", async ({
    page,
    visitor,
  }) => {
    const name = await visitsPage();
    await page.goto(`/p/${name}`);
    // The owner sees the sample, marked as one.
    await expect(visits(page, SAMPLE)).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    const dialog = await shareDialog(page);
    const waits =
      "This page has no data yet. A visitor never sees the sample: they're told the page is waiting for its data. Ask e2e to send it first.";
    await expect(dialog).toContainText(waits);
    await dialog.getByRole("button", { name: "Create link" }).click();
    await expect(dialog).toContainText(waits);
    const link = await linkField(dialog).inputValue();
    await dialog.getByRole("button", { name: "Close" }).click();

    const sealed = visitor.frameLocator("iframe");
    /** What the hub tells the visitor's tab the page shows, whole. */
    const told = async () => (await ask(visitor, `/shared/${name}/data`)).body;
    const neverTheSample = async () => {
      await expect(sealed.locator("body")).not.toContainText(String(SAMPLE));
      await expect(visitor.locator("body")).not.toContainText(String(SAMPLE));
      await expect(visitor.getByText("Sample data", { exact: true })).toHaveCount(0);
      expect(await told()).not.toContain(String(SAMPLE));
    };
    await openLink(visitor, link);
    await expect(sealed.getByText("Waiting for the first data")).toBeVisible();
    await expect(sealed.getByText("It appears here after the agent's next run.")).toBeVisible();
    await neverTheSample();
    expect(JSON.parse(await told())).toMatchObject({
      sample: false,
      delivery: { waiting: true, readOnly: true },
    });
    // Nor is the sample in the frame's own document: it reaches a page only as data.
    const frame = await visitor.request.get(
      (await visitor.locator("iframe").getAttribute("src")) ?? "",
      { headers: { "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "same-origin" } },
    );
    expect(await frame.text()).toContain("Visits: ");
    expect(await frame.text()).not.toContain(String(SAMPLE));
    // There's nothing to download, and no time the data is from.
    await expect(visitor.getByRole("button", { name: "Download data" })).toBeHidden();
    await expect(visitor.getByText(/^Data as of /)).toHaveCount(0);
    // The control: the same question from the owner's tab is answered with the sample.
    expect((await ask(page, `/p/${name}/data`)).body).toContain(String(SAMPLE));

    // A first run that fails leaves the visitor waiting, and says so in the bar.
    expect((await pushData(name, { run_status: "failed" })).status).toBe(200);
    await expect(visitor.getByText(/^Last run failed /)).toHaveText("Last run failed just now");
    await expect(sealed.getByText("Waiting for the first data")).toBeVisible();
    await neverTheSample();

    // The first data arrives in the open tab.
    await send(name, { n: 5 }, asOf);
    await expect(visits(visitor, 5)).toBeVisible();
    await expect(sealed.getByText("Waiting for the first data")).toHaveCount(0);
    await expect(visitor.getByRole("button", { name: "Download data" })).toBeVisible();
    // And the owner's dialog no longer warns.
    await expect(visits(page, 5)).toBeVisible();
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    await expect(linkField(await shareDialog(page))).toHaveValue(link);
    await expect(dialog).not.toContainText("This page has no data yet.");
  });

  // An edit can change the data's shape and clear the data that no longer fits. The owner
  // then sees the new layout on its sample; a visitor waits for the real thing.
  test("an edit that clears the data leaves a visitor waiting, not looking at the new sample", async ({
    page,
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await openLink(visitor, await share(name));
    await expect(visits(visitor, 3)).toBeVisible();
    await page.goto(`/p/${name}`);
    await expect(visits(page, 3)).toBeVisible();

    const cleared = await updatePage(name, {
      base_revision: 1,
      source: source
        .replaceAll("n: number", "weekly: number")
        .replace("Visits: {data.n}", "This week: {data.weekly}"),
      data_schema: {
        type: "object",
        properties: { weekly: { type: "number" } },
        required: ["weekly"],
      },
      sample_data: { weekly: SAMPLE },
      clear_data: true,
    });
    expect(cleared.status, JSON.stringify(cleared.body)).toBe(200);
    // The owner: the new layout on its sample.
    await expect(page.frameLocator("iframe").getByText(`This week: ${SAMPLE}`)).toBeVisible();
    // The visitor: told why there's nothing, in the open tab.
    const sealed = visitor.frameLocator("iframe");
    await expect(sealed.getByText("Waiting for data in the new layout")).toBeVisible();
    await expect(sealed.locator("body")).not.toContainText(String(SAMPLE));
    await expect(sealed.locator("body")).not.toContainText("Visits: 3");
    await expect(visitor.getByRole("button", { name: "Download data" })).toBeHidden();
    const told = (await ask(visitor, `/shared/${name}/data`)).body;
    expect(told).not.toContain(String(SAMPLE));
    expect(JSON.parse(told).delivery).toEqual({
      waiting: true,
      reason: "new_layout",
      readOnly: true,
    });

    await send(name, { weekly: 9 });
    await expect(sealed.getByText("This week: 9")).toBeVisible();
  });
});

test.describe("what visitors see of what the owner did", () => {
  test("off for a new link, chosen before or after it's made, one change at a time", async ({
    page,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await page.goto(`/p/${name}`);
    const posts: string[] = [];
    page.on("request", (r) => {
      if (r.method() === "POST" && new URL(r.url()).pathname === `/p/${name}/share`) {
        posts.push(r.postData() ?? "");
      }
    });
    const dialog = await shareDialog(page);
    await expect(showBox(dialog)).not.toBeChecked();
    await dialog.getByRole("button", { name: "Create link" }).click();
    await expect(linkField(dialog)).toBeVisible();
    await expect(showBox(dialog)).not.toBeChecked();
    expect((await sharing(name)).body.show_state).toBe(false);

    // Ticked: the hub is asked once, and nothing in the dialog can start another change
    // until it answers.
    const release = await hold(page, `/p/${name}/share`);
    await showBox(dialog).click();
    await expect(showBox(dialog)).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "Stop sharing" })).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "New link" })).toBeDisabled();
    release();
    await expect(dialog.getByRole("status")).toContainText("Visitors now see");
    await expect(showBox(dialog)).toBeChecked();
    await expect(showBox(dialog)).toBeEnabled();
    expect(posts).toHaveLength(2);
    expect(JSON.parse(posts[1])).toMatchObject({ action: "show_state", show_state: true });
    expect((await sharing(name)).body.show_state).toBe(true);

    // A new link keeps the choice. Stopping clears it.
    await dialog.getByRole("button", { name: "New link" }).click();
    await expect(dialog.getByRole("status")).toContainText("This is a new link.");
    await expect(showBox(dialog)).toBeChecked();
    await dialog.getByRole("button", { name: "Stop sharing" }).click();
    await expect(dialog.getByRole("status")).toContainText("Sharing stopped.");
    await expect(showBox(dialog)).not.toBeChecked();

    // Ticked before a link is made, it asks nothing until Create link, and the link shows
    // it from the start.
    await showBox(dialog).check();
    expect(posts).toHaveLength(4);
    await dialog.getByRole("button", { name: "Create link" }).click();
    await expect(linkField(dialog)).toBeVisible();
    await expect(showBox(dialog)).toBeChecked();
    expect(JSON.parse(posts[4])).toMatchObject({ action: "on", show_state: true });
    expect((await sharing(name)).body.show_state).toBe(true);

    // Unticked: hidden from now on.
    await showBox(dialog).uncheck();
    await expect(dialog.getByRole("status")).toContainText("Visitors no longer see");
    expect((await sharing(name)).body.show_state).toBe(false);
  });
});

test.describe("a link that stops opening the page", () => {
  test("Stop sharing closes every tab a visitor has open, with nothing pushed, and the link is dead", async ({
    page,
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await page.goto(`/p/${name}`);
    const dialog = await shareDialog(page);
    await dialog.getByRole("button", { name: "Create link" }).click();
    const link = linkOf(await linkField(dialog).inputValue(), name, await pageId(name));

    // Two tabs, and in one the visitor is in the middle of downloading.
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
    const second = await visitor.context().newPage();
    await openLink(second, link);
    await expect(visits(second, 3)).toBeVisible();
    await visitor.getByRole("button", { name: "Download data" }).click();
    await expect(visitor.getByRole("dialog", { name: "Download data" })).toBeVisible();

    const pressed = Date.now();
    await dialog.getByRole("button", { name: "Stop sharing" }).click();
    await expectClosed(visitor);
    await expectClosed(second);
    test.info().annotations.push({
      type: "both tabs closed within",
      description: `${Date.now() - pressed} ms`,
    });
    // The owner is told what it did, and the dialog is back where it started.
    await expect(dialog.getByRole("status")).toHaveText(
      "Sharing stopped. The link no longer opens this page.",
    );
    await expect(dialog.getByRole("button", { name: "Create link" })).toBeFocused();
    await expect(linkField(dialog)).toHaveCount(0);

    // The hub answers this browser nothing more about the page, whatever it still holds.
    expect((await ask(second, `/shared/${name}/data`)).status).toBe(404);
    expect((await ask(second, `/shared/${name}/events`)).status).toBe(404);
    // Data sent now reaches the owner, and no closed tab.
    await send(name, { n: 4 });
    await expect(visits(page, 4)).toBeVisible();
    await expectClosed(visitor);
    await expect(visitor.locator("body")).not.toContainText("Visits: ");

    // Loaded again, the closed tab's address is a link that opens nothing. So is the link
    // opened afresh.
    await visitor.reload();
    await expectNoPage(visitor);
    await visit(second, link.url);
    await expectNoPage(second);

    // Shared again, the page has another link; the first one stays dead.
    await dialog.getByRole("button", { name: "Create link" }).click();
    const again = linkOf(await linkField(dialog).inputValue(), name, link.id);
    expect(again.token).not.toBe(link.token);
    await visitor.reload();
    await expectNoPage(visitor);
    await openLink(second, again);
    await expect(visits(second, 4)).toBeVisible();
  });

  test("New link closes a visitor's open tab; the new link opens the page and the old one doesn't", async ({
    page,
    visitor,
    browser,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await page.goto(`/p/${name}`);
    const dialog = await shareDialog(page);
    await dialog.getByRole("button", { name: "Create link" }).click();
    const old = linkOf(await linkField(dialog).inputValue(), name, await pageId(name));
    await openLink(visitor, old);
    await expect(visits(visitor, 3)).toBeVisible();

    await dialog.getByRole("button", { name: "New link" }).click();
    await expectClosed(visitor);
    await expect(dialog.getByRole("status")).toHaveText(
      "This is a new link. The old one no longer opens this page.",
    );
    await expect(linkField(dialog)).not.toHaveValue(old.url);
    const renewed = linkOf(await linkField(dialog).inputValue(), name, old.id);
    expect(renewed.token).not.toBe(old.token);

    // The old link opens nothing: in the browser that had the page open, and in one that
    // never did.
    await visit(visitor, old.url);
    await expectNoPage(visitor);
    expect((await ask(visitor, `/shared/${name}/data`)).status).toBe(404);
    const stranger = await browser.newContext({ storageState: nobody });
    try {
      const tab = await stranger.newPage();
      await tab.goto(old.url);
      await expectNoPage(tab);
      // The new one opens the page, for both.
      await openLink(tab, renewed);
      await expect(visits(tab, 3)).toBeVisible();
    } finally {
      await stranger.close();
    }
    await openLink(visitor, renewed);
    await expect(visits(visitor, 3)).toBeVisible();
  });

  test("deleting the page closes a visitor's open tab", async ({ page, visitor }) => {
    const title = unique("Deletable");
    const name = await visitsPage(title);
    await send(name, { n: 3 });
    const link = await share(name);
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();

    await page.goto(`/p/${name}`);
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: `Delete “${title}”?` });
    await expect(dialog).toContainText("for you and for anyone you shared it with");
    await dialog.getByRole("button", { name: "Delete this page" }).click();
    await expect(page).toHaveURL(`${hubURL}/`);

    await expectClosed(visitor);
    await visitor.reload();
    await expectNoPage(visitor);
    expect((await ask(visitor, `/shared/${name}/data`)).status).toBe(404);
  });

  // The name is all a link's address says, and names are used again. What a browser was
  // given for the first page must open nothing of the second: not its link, not its tab
  // left open, not its cookie.
  test("a page deleted and made again under its name isn't opened by the old link, the old tab or the old cookie", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 1 });
    const old = await share(name);
    await openLink(visitor, old);
    await expect(visits(visitor, 1)).toBeVisible();

    // The open tab doesn't hear of the page while it's gone: when it next looks, another
    // page has the name, with data, shared by a link of its own.
    const release = await hold(visitor, `/shared/${name}/data`);
    await deletePage(name, old.id);
    await visitsPage("Another page", name);
    await send(name, { n: 77 });
    const fresh = await share(name);
    expect(fresh.id).not.toBe(old.id);
    expect(fresh.token).not.toBe(old.token);
    release();

    await expectClosed(visitor);
    await expect(visitor.locator("body")).not.toContainText("77");
    expect((await ask(visitor, `/shared/${name}/data`)).status).toBe(404);
    // The old link, loaded again in that tab and opened in a new one.
    await visitor.reload();
    await expectNoPage(visitor);
    const tab = await visitor.context().newPage();
    await tab.goto(old.url);
    await expectNoPage(tab);
    // The old token under the new page's cookie name, as if the browser had been handed it.
    await visitor
      .context()
      .addCookies([
        { name: `hitokoma_s_${fresh.id}`, value: old.token, url: hubURL, httpOnly: true },
      ]);
    expect((await ask(tab, `/shared/${name}/data`)).status).toBe(404);
    await tab.goto(`/s/${name}`);
    await expectNoPage(tab);

    // The control: the new page's own link opens it, in the same browser.
    await openLink(tab, fresh);
    await expect(visits(tab, 77)).toBeVisible();
    await expect(tab.getByRole("heading", { name: "Another page" })).toBeVisible();
  });

  test("a link replaced while a visitor's tab was hidden: shown again, the tab closes", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    const streams: Request[] = [];
    visitor.on("request", (r) => {
      if (new URL(r.url()).pathname === `/shared/${name}/events`) streams.push(r);
    });
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
    expect(streams).toHaveLength(1);

    // A hidden tab stops listening, so it isn't there to be told.
    await setHidden(visitor, true);
    await share(name, "new");
    await send(name, { n: 4 });
    await setHidden(visitor, false);
    await expectClosed(visitor);
    await expect(visitor.locator("body")).not.toContainText("Visits: 4");
    // It had stopped listening: coming back, it asked for the stream again.
    await expect.poll(() => streams.length).toBeGreaterThan(1);
  });

  test("Back and Forward after sharing stopped show no page", async ({ visitor }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
    await visitor.goto(`${attackerURL}/control`);
    // The control: while the link works, Back shows the page again.
    await visitor.goBack();
    await expect(visits(visitor, 3)).toBeVisible();
    expect(visitor.url()).toBe(link.url);
    await visitor.goForward();
    await expect(visitor.getByText("control page")).toBeVisible();

    await stopSharing(name);
    await visitor.goBack();
    await expectNoPage(visitor);
    await expect(visitor.locator("body")).not.toContainText("Visits: ");
    await visitor.goForward();
    await visitor.goBack();
    await expectNoPage(visitor);
  });

  // The link's screen hands the token over, checks the browser kept the cookie, and loads
  // the address again. Sharing can stop at any point on the way.
  test("sharing stopped after the link's screen checked the cookie, before it loads the page: no page", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    let loads = 0;
    await visitor.route(
      (url) => url.pathname === `/s/${name}`,
      async (route) => {
        // The second load of the address is the one that would show the page.
        if (route.request().method() === "GET" && ++loads === 2) await stopSharing(name);
        await route.continue();
      },
    );
    await visitor.goto(link.url);
    await expectNoPage(visitor);
    expect(loads).toBe(2);
    await expect(visitor.locator("body")).not.toContainText("Visits: ");
  });

  test("sharing stopped after the link's screen handed the token over, before it checks the cookie: the screen says the link opens nothing", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    let checks = 0;
    await visitor.route(
      (url) => url.pathname === `/shared/${name}/data`,
      async (route) => {
        if (route.request().method() === "HEAD" && ++checks === 1) await stopSharing(name);
        await route.continue();
      },
    );
    await visitor.goto(link.url);
    await expect(visitor.getByRole("heading", { name: "Opening the page…" })).toBeHidden();
    expect(checks).toBe(1);
    // No page, whatever the screen says.
    await expect(visitor.locator("iframe")).toHaveCount(0);
    await expect(sharedChip(visitor)).toHaveCount(0);
    await expect(visitor.locator("body")).not.toContainText("Visits: ");
    // And the screen says what happened. This browser kept its cookie, so cookies aren't
    // the reason, and allowing them wouldn't help.
    expect(await visitor.context().cookies()).toHaveLength(1);
    await expect(visitor.getByRole("heading")).toHaveText("This link doesn't open a page");
  });
});

test.describe("the owner's own browser", () => {
  test("the owner opens the link signed in and gets a visitor's view; stopping closes that tab and leaves their own", async ({
    page,
    context,
  }) => {
    const title = unique("Visits");
    const name = await visitsPage(title);
    await page.goto(`/p/${name}`);
    await expect(visits(page, SAMPLE)).toBeVisible();
    const dialog = await shareDialog(page);
    await dialog.getByRole("button", { name: "Create link" }).click();
    const link = linkOf(await linkField(dialog).inputValue(), name, await pageId(name));
    await dialog.getByRole("button", { name: "Close" }).click();

    // A second tab of the same browser, with the owner's session in it.
    const tab = await context.newPage();
    const asked: string[] = [];
    tab.on("request", (r) => asked.push(new URL(r.url()).pathname));
    // The owner's session is no way in: the address without its token opens nothing.
    await tab.goto(`/s/${name}`);
    await expectNoPage(tab);
    await openLink(tab, link);
    // A visitor's view in every way: waiting where the owner's own tab shows the sample,
    // and none of the owner's controls.
    await expect(tab.frameLocator("iframe").getByText("Waiting for the first data")).toBeVisible();
    await expect(tab.frameLocator("iframe").locator("body")).not.toContainText(String(SAMPLE));
    await expect(tab.getByRole("heading", { name: title })).toBeVisible();
    for (const control of ["Share", "Delete", "Sign out"]) {
      await expect(tab.getByRole("button", { name: control, exact: true })).toHaveCount(0);
    }
    await expect(tab.getByText("Sample data", { exact: true })).toHaveCount(0);
    // And it asked for nothing the owner's session opens.
    expect(asked.filter((path) => path === "/" || path.startsWith("/p/"))).toEqual([]);
    expect(asked).toContain(`/shared/${name}/data`);
    expect(asked).toContain(`/frame/s/${name}`);

    await send(name, { n: 3 });
    await expect(visits(tab, 3)).toBeVisible();
    await expect(visits(page, 3)).toBeVisible();

    // Stopped from the owner's own tab: the link's tab closes as a visitor's would.
    await (await shareDialog(page)).getByRole("button", { name: "Stop sharing" }).click();
    await expectClosed(tab);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await tab.reload();
    await expectNoPage(tab);
    // The owner's own tab goes on: the page, its next data, and its controls.
    await send(name, { n: 4 });
    await expect(visits(page, 4)).toBeVisible();
    await expect(page.getByRole("button", { name: "Share", exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Delete", exact: true })).toBeVisible();
    expect((await ask(page, `/p/${name}/data`)).status).toBe(200);
  });

  test("New link in a dialog left open after sharing stopped in another tab doesn't share the page again", async ({
    page,
    context,
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await page.goto(`/p/${name}`);
    const dialog = await shareDialog(page);
    await dialog.getByRole("button", { name: "Create link" }).click();
    const link = linkOf(await linkField(dialog).inputValue(), name, await pageId(name));

    // Another tab of the owner's stops the sharing. The first dialog still shows the link.
    const other = await context.newPage();
    await other.goto(`/p/${name}`);
    await (await shareDialog(other)).getByRole("button", { name: "Stop sharing" }).click();
    await expect(other.getByRole("dialog").getByRole("status")).toContainText("Sharing stopped.");
    await expect(linkField(dialog)).toHaveValue(link.url);

    await dialog.getByRole("button", { name: "New link" }).click();
    // The dialog shows how things stand: not shared, why nothing was replaced, and the way
    // to share again.
    await expect(dialog.getByRole("status")).toContainText("this page isn't shared any more");
    await expect(dialog.getByRole("button", { name: "Create link" })).toBeVisible();
    await expect(linkField(dialog)).toHaveCount(0);
    await expect(dialog.getByRole("button", { name: "New link" })).toHaveCount(0);
    await expect(dialog.getByRole("button", { name: "Stop sharing" })).toHaveCount(0);
    // And nothing is shared.
    expect((await sharing(name)).body.shared).toBe(false);
    await visitor.goto(link.url);
    await expectNoPage(visitor);

    // Shared again elsewhere before "Create link" is pressed here: a page has one link,
    // whoever asks, so the dialog shows the one it was given and makes no other.
    const again = await share(name);
    await dialog.getByRole("button", { name: "Create link" }).click();
    await expect(linkField(dialog)).toHaveValue(again.url);
    expect((await sharing(name)).body.url).toBe(again.url);
  });

  // A dialog asks the hub about the page it was opened for, by that page's hidden id. The
  // page can be deleted, and another made under its name, before the owner's tab has seen
  // it: the dialog's keys must not then share, or stop sharing, a page the owner never
  // opened it for. Once the tab does see it, it starts again on the new page, and the
  // dialog is gone.
  test("keys of a Share dialog left open while the page was deleted and made again change nothing of the new page", async ({
    page,
    context,
  }) => {
    /** A page with its Share dialog open, then deleted and made again behind the dialog. */
    const leftOpen = async (tab: Page, shared: boolean) => {
      const name = await visitsPage("The first page");
      const id = await pageId(name);
      if (shared) await share(name);
      await tab.goto(`/p/${name}`);
      await expect(visits(tab, SAMPLE)).toBeVisible();
      const dialog = await shareDialog(tab);
      const key = dialog.getByRole("button", { name: shared ? "Stop sharing" : "Create link" });
      await expect(key).toBeVisible();
      // The tab doesn't see the page gone: when it next looks, another page has the name.
      const release = await hold(tab, `/p/${name}/data`);
      await deletePage(name, id);
      await visitsPage("Another page", name);
      await send(name, { n: 77 });
      const link = shared ? await share(name) : undefined;
      // Pressed now, the key's request names the first page, and the hub refuses it.
      const answer = tab.waitForResponse(
        (r) => r.url() === `${hubURL}/p/${name}/share` && r.request().method() === "POST",
      );
      await key.click();
      expect((await answer).status()).toBe(400);
      expect(await (await answer).text()).toContain("isn't the page you were looking at");
      // The tab learns the page is another one, and starts again on it: no dialog.
      release();
      await expect(visits(tab, 77)).toBeVisible();
      await expect(tab.getByRole("dialog")).toHaveCount(0);
      return { name, link };
    };

    // "Create link", in a dialog opened for a page that wasn't shared.
    const created = await leftOpen(page, false);
    expect((await sharing(created.name)).body.shared).toBe(false);
    // "Stop sharing", in a dialog opened for a page that was.
    const stopped = await leftOpen(await context.newPage(), true);
    expect((await sharing(stopped.name)).body.url).toBe(stopped.link?.url);
  });

  // Another site, in the browser that holds the owner's session. On this machine it shares
  // the hub's host name, so the browser counts it as the same site and sends the session
  // along: only the hub's own check of where a request comes from stands in the way.
  test("another site open in the owner's browser can't share a page, stop its sharing or replace its link", async ({
    page,
  }) => {
    const unshared = await visitsPage();
    const shared = await visitsPage();
    const link = await share(shared);
    /**
     * The Share dialog's request, from wherever the tab is now. As JSON it's what the dialog
     * sends, and from another site a browser asks the hub's leave first. As plain text a
     * browser sends it unasked, from anywhere, without reading the answer.
     */
    const press = (name: string, id: string, action: string, as: "json" | "text") =>
      page.evaluate(
        async ([url, body, as]) => {
          try {
            const res = await fetch(url, {
              method: "POST",
              mode: as === "json" ? "cors" : "no-cors",
              credentials: "include",
              headers: { "Content-Type": as === "json" ? "application/json" : "text/plain" },
              body,
            });
            return `sent, answered ${res.type === "opaque" ? "unseen" : res.status}`;
          } catch (err) {
            return `threw ${(err as Error).name}`;
          }
        },
        [`${hubURL}/p/${name}/share`, JSON.stringify({ action, id }), as] as const,
      );

    await page.goto(`${attackerURL}/control`);
    const said: string[] = [];
    for (const as of ["text", "json"] as const) {
      said.push(await press(unshared, await pageId(unshared), "on", as));
      said.push(await press(shared, link.id, "off", as));
      said.push(await press(shared, link.id, "new", as));
    }
    test
      .info()
      .annotations.push({ type: "the other site's requests", description: said.join("; ") });
    expect((await sharing(unshared)).body.shared).toBe(false);
    expect((await sharing(shared)).body.url).toBe(link.url);

    // The control: the dialog's request from the hub's own page does share the page.
    await page.goto(`/p/${unshared}`);
    expect(await press(unshared, await pageId(unshared), "on", "json")).toBe("sent, answered 200");
    expect((await sharing(unshared)).body.shared).toBe(true);
  });
});

test.describe("what a visitor can't do", () => {
  test("a visitor's screen has none of the owner's controls, and the owner's routes refuse their browser", async ({
    page,
    visitor,
  }) => {
    const title = unique("Visits");
    const name = await visitsPage(title);
    await send(name, { n: 3 });
    const link = await share(name);
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();

    // The bar: the title, who made it, how fresh it is and the download. Nothing else to
    // press, and nowhere to go: the logo isn't a link, since home is the owner's.
    for (const control of ["Share", "Delete", "Sign out"]) {
      await expect(visitor.getByRole("button", { name: control, exact: true })).toHaveCount(0);
    }
    await expect(visitor.getByText("Sample data", { exact: true })).toHaveCount(0);
    await expect(visitor.locator("header").getByRole("link")).toHaveCount(0);
    await expect(visitor.locator("header").getByRole("button")).toHaveText(["Download data"]);

    // What the owner's screen asks the hub, asked from the visitor's tab.
    const refused = {
      "the page's data": await ask(visitor, `/p/${name}/data`),
      "the page's events": await ask(visitor, `/p/${name}/events`),
      "how sharing stands": await ask(visitor, `/p/${name}/share`),
      "a new link": await ask(visitor, `/p/${name}/share`, { action: "new", id: link.id }),
      "stop sharing": await ask(visitor, `/p/${name}/share`, { action: "off", id: link.id }),
      "delete the page": await ask(visitor, `/p/${name}/delete`, { id: link.id }),
      "keep what's done on it": await ask(visitor, `/p/${name}/state`, {
        id: link.id,
        layout_rev: 1,
        state: '{"ticked":["oats"]}',
      }),
      "the page's screen": await ask(visitor, `/p/${name}`),
      "the home screen": await ask(visitor, "/"),
      "the agents' API": await ask(visitor, `/api/v1/pages/${name}`),
    };
    for (const [what, answer] of Object.entries(refused)) {
      expect(answer.status, what).toBe(401);
      // Nothing of the page or its link comes with the refusal.
      expect(answer.body, what).not.toContain(title);
      expect(answer.body, what).not.toContain(link.token);
    }
    // The owner's frame, asked for as a frame on the hub's page; and the control, the
    // visitor's own frame asked for the same way.
    expect(await frameStatus(visitor, `/frame/p/${name}?g=${link.id}&r=1`)).toBe(401);
    expect(await frameStatus(visitor, `/frame/s/${name}?g=${link.id}&r=1`)).toBe(200);
    // The owner's sign-out, which a visitor's browser has no session for, takes nothing
    // from the visitor.
    await ask(visitor, "/signout", {});

    // Nothing changed: the page is there, shared by the same link, and the tab still open.
    expect((await getPage(name)).status).toBe(200);
    expect((await sharing(name)).body.url).toBe(link.url);
    expect((await ask(visitor, `/shared/${name}/data`)).status).toBe(200);
    await send(name, { n: 4 });
    await expect(visits(visitor, 4)).toBeVisible();
    // Typed into the address bar, the page's own address asks a visitor to sign in.
    const res = await visitor.goto(`/p/${name}`);
    expect(res?.status()).toBe(401);
    await expect(visitor.getByRole("heading", { name: "Sign in to open this hub" })).toBeVisible();

    // The control: the same questions from the owner's tab are answered.
    await page.goto(`/p/${name}`);
    expect((await ask(page, `/p/${name}/data`)).status).toBe(200);
    expect((await ask(page, `/p/${name}/events`)).status).toBe(200);
    expect((await ask(page, `/p/${name}/share?id=${link.id}`)).body).toContain(link.token);
  });

  test("one page's link opens no other page, shared or not", async ({ visitor }) => {
    const mine = await visitsPage();
    const shared = await visitsPage();
    const unshared = await visitsPage();
    for (const name of [mine, shared, unshared]) await send(name, { n: 3 });
    const link = await share(mine);
    const other = await share(shared);
    const ids = { [shared]: other.id, [unshared]: await pageId(unshared) };
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();

    const tries = async (name: string) => ({
      data: (await ask(visitor, `/shared/${name}/data`)).status,
      events: (await ask(visitor, `/shared/${name}/events`)).status,
      // The other page's frame by its real id, and by the id of the page this browser holds.
      frame: await frameStatus(visitor, `/frame/s/${name}?g=${ids[name] ?? link.id}&r=1`),
      "frame, by this page's id": await frameStatus(visitor, `/frame/s/${name}?g=${link.id}&r=1`),
    });
    const nothing = { data: 404, events: 404, frame: 404, "frame, by this page's id": 404 };
    for (const name of [shared, unshared]) {
      expect(await tries(name), name).toEqual(nothing);
    }
    // This page's token under each other page's cookie name, as if the browser had been
    // handed it: a cookie opens a page only with that page's own token.
    await visitor.context().addCookies(
      Object.values(ids).map((id) => ({
        name: `hitokoma_s_${id}`,
        value: link.token,
        url: hubURL,
        httpOnly: true,
      })),
    );
    for (const name of [shared, unshared]) {
      expect(await tries(name), `${name}, with a forged cookie`).toEqual(nothing);
    }
    // The control: asked the same way, the page this browser holds the link to answers.
    expect(await tries(mine)).toEqual({
      data: 200,
      events: 200,
      frame: 200,
      "frame, by this page's id": 200,
    });

    // Nor do the other pages' addresses open, alone or with this page's token.
    const tab = await visitor.context().newPage();
    for (const address of [`/s/${shared}`, `/s/${shared}#${link.token}`, `/s/${unshared}`]) {
      await visit(tab, address);
      await expectNoPage(tab);
    }
    // A browser can hold two pages' links at once, each its own cookie: opening the other
    // page's link takes nothing from the first.
    await openLink(tab, other);
    await expect(visits(tab, 3)).toBeVisible();
    expect((await ask(visitor, `/shared/${mine}/data`)).status).toBe(200);
    expect((await ask(visitor, `/shared/${shared}/data`)).status).toBe(200);
    expect((await ask(visitor, `/shared/${unshared}/data`)).status).toBe(404);
  });

  test("a visitor downloads the data, with what the page doesn't show", async ({ visitor }) => {
    const title = unique("Visitors");
    const name = await visitsPage(title);
    const data = {
      n: 3,
      rows: [
        { who: "Dana", visits: 2 },
        { who: "Sam", visits: 1 },
      ],
    };
    // Noon UTC, so the file's date is the same in any time zone.
    const noon = "2026-11-16T12:00:00Z";
    await send(name, data, noon);
    await openLink(visitor, await share(name));
    await expect(visits(visitor, 3)).toBeVisible();

    await visitor.getByRole("button", { name: "Download data" }).click();
    const dialog = visitor.getByRole("dialog", { name: "Download data" });
    await expect(dialog).toContainText(`The data this page shows, as of ${shown(noon)}.`);
    const file = `${title.toLowerCase()}-2026-11-16`;
    await expect(dialog.getByRole("listitem")).toHaveText([
      new RegExp(`^${file}\\.csv\\s*2 rows, for spreadsheets`),
      new RegExp(`^${file}\\.json\\s*Everything the agent sent`),
    ]);
    const json = await saved(
      visitor,
      dialog.getByRole("button", { name: `Download ${file}.json` }),
    );
    expect(json.name).toBe(`${file}.json`);
    expect(JSON.parse(json.bytes.toString("utf8"))).toEqual(data);
    const csv = await saved(visitor, dialog.getByRole("button", { name: `Download ${file}.csv` }));
    expect(csv.name).toBe(`${file}.csv`);
    expect(csv.bytes.toString("utf8").slice(1).split("\r\n")).toEqual([
      "who,visits",
      "Dana,2",
      "Sam,1",
      "",
    ]);
  });

  test("a visitor's answer button is disabled and says why; the owner's isn't", async ({
    page,
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await openLink(visitor, await share(name));
    const button = (page: Page) =>
      page.frameLocator("iframe").getByRole("button", { name: "Acknowledge" });
    await expect(button(visitor)).toBeDisabled();
    await expect(button(visitor)).toHaveAttribute("title", "Only this page's owner can answer");
    // The hub tells the page so with the data it hands it.
    expect(JSON.parse((await ask(visitor, `/shared/${name}/data`)).body).delivery).toEqual({
      data: { n: 3 },
      readOnly: true,
    });

    // The control: the same page, as its owner sees it.
    await page.goto(`/p/${name}`);
    await expect(button(page)).toBeEnabled();
    await expect(button(page)).not.toHaveAttribute("title");
    expect(JSON.parse((await ask(page, `/p/${name}/data`)).body).delivery).toEqual({
      data: { n: 3 },
    });
  });
});

test.describe("the link's token", () => {
  test("it's in no request's address across a whole visit, and nowhere a script can read it", async ({
    page,
    visitor,
  }) => {
    const title = unique("Visits");
    const name = await visitsPage(title);
    await send(name, { n: 3 }, asOf);
    const link = await share(name);
    // Every request this browser makes, of anyone, and every answer it gets.
    const asked: Request[] = [];
    const answered: Response[] = [];
    // The hub's screens, the frame and what the tab fetched, each read as it arrives: a
    // browser drops a screen's text when the tab moves on. A stream of events has no end,
    // and neither, to Chromium, has an answer whose text the page never read.
    const bodies: string[] = [];
    visitor.context().on("request", (r) => asked.push(r));
    visitor.context().on("response", (r) => {
      answered.push(r);
      const kind = r.request().resourceType();
      if (["document", "fetch", "xhr"].includes(kind) && !r.url().endsWith("/events")) {
        r.text().then(
          (text) => bodies.push(text),
          () => {},
        );
      }
    });

    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
    // The address bar keeps the link, to copy or to load again.
    expect(visitor.url()).toBe(link.url);
    expect(await visitor.evaluate(() => location.hash)).toBe(`#${link.token}`);

    // The cookie is this page's alone, kept from scripts, and gone when the browser closes.
    const cookies = await visitor.context().cookies();
    expect(cookies).toHaveLength(1);
    expect(cookies[0]).toMatchObject({
      name: `hitokoma_s_${link.id}`,
      value: link.token,
      path: "/",
      httpOnly: true,
      sameSite: "Lax",
      expires: -1,
    });
    expect(await visitor.evaluate(() => document.cookie)).toBe("");

    // The stream the tab listens on says which page and which revisions, and nothing else.
    const event = await visitor.evaluate(async (path) => {
      const res = await fetch(path);
      const reader = (res.body as ReadableStream<Uint8Array>).getReader();
      const { value } = await reader.read();
      await reader.cancel();
      return new TextDecoder().decode(value);
    }, `/shared/${name}/events`);
    expect(event).toMatch(/^data: \{"page_id":"[\w-]+","layout_rev":1,"data_rev":\d+\}\n\n/);
    expect(event).toContain(link.id);
    expect(event).not.toContain(link.token);

    // The rest of a visit: new data, a download, the browser closed and opened again,
    // sharing stopped, a reload.
    await send(name, { n: 4 });
    await expect(visits(visitor, 4)).toBeVisible();
    await visitor.getByRole("button", { name: "Download data" }).click();
    await visitor.getByRole("dialog").getByRole("button", { name: "Close" }).click();
    // A browser that was closed has lost the cookie. The link, still in the address bar,
    // opens the page again.
    await visitor.context().clearCookies();
    await visitor.reload();
    await expect(sharedChip(visitor)).toBeVisible();
    await expect(visits(visitor, 4)).toBeVisible();
    expect(await visitor.context().cookies()).toHaveLength(1);
    // What agents and the owner's screens are told of a shared page, while it is one.
    expect(JSON.stringify((await getPage(name)).body)).not.toContain(link.token);
    for (const screen of [`/p/${name}`, "/"]) {
      const html = await (await page.request.get(screen)).text();
      expect(html).toContain(title);
      expect(html).not.toContain(link.token);
    }
    await stopSharing(name);
    await expectClosed(visitor);
    await visitor.reload();
    await expectNoPage(visitor);

    // No address carried the token, and no header but the cookie's.
    const carried = (r: Request) =>
      r.url().includes(link.token) ||
      JSON.stringify({ ...r.headers(), cookie: "" }).includes(link.token);
    const paths = (requests: Request[]) =>
      requests.map((r) => `${r.method()} ${new URL(r.url()).pathname}`);
    test.info().annotations.push({ type: "requests seen", description: `${asked.length}` });
    expect(asked.length).toBeGreaterThan(30);
    expect(paths(asked.filter(carried))).toEqual([]);
    // It was handed over in the body of the link screen's one request, and nowhere else.
    const handed = paths(asked.filter((r) => r.postData()?.includes(link.token)));
    expect(new Set(handed)).toEqual(new Set([`POST /s/${name}`]));
    // No answer carried it back: the shared view, the frame's document or the page's data,
    // all of which were read.
    for (const part of [`data-title="${title}"`, "Visits: ", '"delivery":{"data":{"n":4}']) {
      await expect
        .poll(() => bodies.filter((body) => body.includes(part)).length, part)
        .toBeGreaterThan(0);
    }
    expect(bodies.filter((body) => body.includes(link.token))).toEqual([]);
    // The link's address is kept from other sites, search engines and the browser's cache.
    const screens = answered.filter(
      (r) => r.request().resourceType() === "document" && r.url() === `${hubURL}/s/${name}`,
    );
    expect(screens.length).toBeGreaterThanOrEqual(3);
    for (const screen of screens) {
      expect(screen.headers()).toMatchObject({
        "referrer-policy": "no-referrer",
        "x-robots-tag": "noindex",
        "cache-control": "no-store",
      });
    }

    // The control: a request that does carry the token in its address is seen.
    await visitor.evaluate((t) => fetch(`/healthz?leak=${t}`), link.token);
    expect(paths(asked.filter(carried))).toEqual(["GET /healthz"]);
  });

  // The hub answers under one name. Reached by this machine's other name, it sends the
  // browser on, and the browser takes the part after the # with it.
  test("a link opened under this machine's other name still opens, with the token in no address", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    const asked: Request[] = [];
    visitor.context().on("request", (r) => asked.push(r));
    const res = await visitor.goto(link.url.replace("127.0.0.1", "localhost"));
    await expect(sharedChip(visitor)).toBeVisible();
    await expect(visits(visitor, 3)).toBeVisible();
    expect(visitor.url()).toBe(link.url);
    // It was sent on once, from the other name.
    const first = asked[0];
    expect(first.url()).toBe(`http://localhost:${hubPort}/s/${name}`);
    expect((await first.response())?.status()).toBe(307);
    expect(res?.request().redirectedFrom()).toBe(first);
    expect(asked.filter((r) => r.url().includes(link.token))).toEqual([]);
  });
});

test.describe("the link's screen", () => {
  test("no token, a wrong token, a page that isn't shared and a name no page has all get the same screen", async ({
    visitor,
  }) => {
    const title = unique("Visits");
    const name = await visitsPage(title);
    const unshared = await visitsPage(title);
    for (const page of [name, unshared]) await send(page, { n: 3 });
    const link = await share(name);
    const nobodys = unique("never-made");
    const wrong = `${link.token.slice(0, -1)}${link.token.endsWith("A") ? "B" : "A"}`;

    const addresses = {
      "no token": `/s/${name}`,
      "an empty token": `/s/${name}#`,
      "a wrong token": `/s/${name}#${wrong}`,
      "a page that isn't shared": `/s/${unshared}#${link.token}`,
      "a name no page has": `/s/${nobodys}#${link.token}`,
      "a name no page could have": `/s/No%20Such%20Page!#${link.token}`,
    };
    for (const [what, address] of Object.entries(addresses)) {
      await test.step(what, async () => {
        const res = await visit(visitor, address);
        expect(res?.status()).toBe(200);
        await expectNoPage(visitor);
        await expect(visitor.getByText("Ask whoever sent you the link")).toBeVisible();
        await expect(visitor.locator("body")).not.toContainText(title);
        await expect(visitor).toHaveTitle("Shared page · Hitokoma");
      });
    }
    expect(await visitor.context().cookies()).toEqual([]);

    // To a browser that holds nothing, the hub answers every name alike: the screen, and
    // the refusal of a token.
    const screens = await Promise.all(
      [name, unshared, nobodys].map(async (n) => (await ask(visitor, `/s/${n}`)).body),
    );
    expect(screens[0]).toContain("Opening the page…");
    expect(screens[0]).not.toContain(title);
    expect(new Set(screens).size).toBe(1);
    const refusals = await Promise.all(
      [name, unshared, nobodys].map((n) => ask(visitor, `/s/${n}`, { token: wrong })),
    );
    expect(refusals[0]).toEqual({
      status: 404,
      body: `${JSON.stringify({ error: "this link doesn't open a page" })}\n`,
    });
    expect(refusals[1]).toEqual(refusals[0]);
    expect(refusals[2]).toEqual(refusals[0]);

    // The control: the right token at the right address opens the page.
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
  });

  test("without JavaScript, the link's screen says it needs it", async ({ browser }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    const context = await browser.newContext({ storageState: nobody, javaScriptEnabled: false });
    try {
      const tab = await context.newPage();
      await tab.goto(link.url);
      await expect(tab.getByRole("heading")).toHaveText("Opening the page…");
      // As the browser draws it: Playwright's own reading of a page's text leaves out what
      // a page says only without scripts.
      await expect(tab.locator("main")).toContainText("This page needs JavaScript to open.", {
        useInnerText: true,
      });
      await expect(tab.locator("iframe")).toHaveCount(0);
    } finally {
      await context.close();
    }
  });

  test("when the hub can't take the token, the link's screen says so and keeps the link", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    // The token never reaches the hub, and then the hub fails to answer it.
    const failures = [
      (route: Route) => route.abort(),
      (route: Route) => route.fulfill({ status: 500, body: "internal error" }),
    ];
    const handing = (url: URL) => url.pathname === `/s/${name}`;
    for (const fail of failures) {
      await visitor.route(handing, (route) =>
        route.request().method() === "POST" ? fail(route) : route.continue(),
      );
      await visit(visitor, link.url);
      await expect(visitor.getByRole("heading")).toHaveText("The page didn't open");
      await expect(visitor.getByText("load this address again")).toBeVisible();
      await expect(visitor.locator("iframe")).toHaveCount(0);
      expect(visitor.url()).toBe(link.url);
      await visitor.unroute(handing);
    }
    // Loaded again as the screen says, with the hub back, the address opens the page.
    await visitor.reload();
    await expect(sharedChip(visitor)).toBeVisible();
    await expect(visits(visitor, 3)).toBeVisible();
  });

  // Firefox refuses every cookie with one preference. Chromium has a setting for the same,
  // kept in a profile's preferences, which only the full browser reads: the headless shell
  // the other tests run in ignores it. So this test launches a browser of its own.
  test("a browser that refuses cookies is told to allow them", async ({
    playwright,
    browserName,
    visitor,
  }) => {
    test.skip(browserName === "webkit", "no way to make WebKit refuse cookies from here");
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    const profile = mkdtempSync(join(tmpdir(), "hitokoma-no-cookies-"));
    let close: () => Promise<void> = async () => {};
    try {
      let tab: Page;
      if (browserName === "firefox") {
        const browser = await playwright.firefox.launch({
          firefoxUserPrefs: { "network.cookie.cookieBehavior": 2 },
        });
        close = () => browser.close();
        tab = await (await browser.newContext({ storageState: nobody })).newPage();
      } else {
        mkdirSync(join(profile, "Default"));
        writeFileSync(
          join(profile, "Default", "Preferences"),
          JSON.stringify({ profile: { default_content_setting_values: { cookies: 2 } } }),
        );
        const context = await playwright.chromium
          .launchPersistentContext(profile, { channel: "chromium" })
          .catch((err: Error) => {
            if (!err.message.includes("Executable doesn't exist")) throw err;
            return null;
          });
        if (!context) {
          test.skip(true, "the full Chromium isn't installed: npx playwright install chromium");
          return;
        }
        close = () => context.close();
        tab = context.pages()[0] ?? (await context.newPage());
      }
      await tab.goto(link.url);
      await expect(
        tab.getByRole("heading", { name: "Allow cookies to open this page" }),
      ).toBeVisible();
      await expect(tab.getByText("this browser didn't keep it")).toBeVisible();
      await expect(tab.locator("iframe")).toHaveCount(0);
      await expect(tab.locator("body")).not.toContainText("Visits: ");
      expect(await tab.context().cookies()).toEqual([]);
      // The link is still in the address bar, to open again once cookies are allowed.
      expect(tab.url()).toBe(link.url);
    } finally {
      await close();
      rmSync(profile, { recursive: true, force: true });
    }
    // The control: the same link in a browser that keeps cookies opens the page.
    await openLink(visitor, link);
    await expect(visits(visitor, 3)).toBeVisible();
  });
});

// What the hub is to do after its review, and doesn't yet: these fail until it does.
test.describe("screens left open while things change under them", () => {
  test("a choice ticked in a Share dialog left open after another tab replaced the link is refused, and the dialog shows how it stands", async ({
    page,
    context,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    await share(name);
    await page.goto(`/p/${name}`);
    const dialog = await shareDialog(page);
    const before = await linkField(dialog).inputValue();

    // Another tab stops sharing and shares again, with the owner's state hidden. This
    // dialog still shows the old link.
    const other = await context.newPage();
    await other.goto(`/p/${name}`);
    const otherDialog = await shareDialog(other);
    await otherDialog.getByRole("button", { name: "Stop sharing" }).click();
    await expect(otherDialog.getByRole("status")).toContainText("Sharing stopped.");
    await otherDialog.getByRole("button", { name: "Create link" }).click();
    await expect(linkField(otherDialog)).toBeVisible();
    const after = await linkField(otherDialog).inputValue();
    await expect(linkField(dialog)).toHaveValue(before);

    // Ticked here, it would show the owner's state on a link this dialog never showed.
    await showBox(dialog).click();
    await expect(dialog.getByRole("status")).toContainText("changed in another tab");
    await expect(linkField(dialog)).toHaveValue(after);
    await expect(showBox(dialog)).not.toBeChecked();
    expect((await sharing(name)).body.show_state).toBe(false);
    // Ticked again, now on the link it shows, it's made.
    await showBox(dialog).click();
    await expect(dialog.getByRole("status")).toContainText("Visitors now see");
    expect((await sharing(name)).body).toMatchObject({ show_state: true, url: after });
  });

  test("on the link's screen, a token put after the # is tried without loading the address again", async ({
    visitor,
  }) => {
    const name = await visitsPage();
    await send(name, { n: 3 });
    const link = await share(name);
    await visitor.goto(`/s/${name}#not-the-token`);
    await expectNoPage(visitor);
    // The reader pastes the right link over the wrong one. Only the part after the #
    // differs, so the browser loads nothing: the screen is the same document.
    await visitor.evaluate((token) => {
      location.hash = token;
    }, link.token);
    expect(visitor.url()).toBe(link.url);
    await expect(sharedChip(visitor)).toBeVisible();
    await expect(visits(visitor, 3)).toBeVisible();
  });

  // A page can be deleted, and another made under its name, while one of the owner's
  // dialogs is open and before their tab has seen it. The dialog was opened for the first
  // page and acts for that one. When the tab does see the change it starts again on the new
  // page, with no dialog.
  test("New link in a dialog left open on a page since deleted and made again shows an error, never the other page's link", async ({
    page,
  }) => {
    const name = await visitsPage("The first page");
    const first = await share(name);
    await page.goto(`/p/${name}`);
    await expect(visits(page, SAMPLE)).toBeVisible();
    const dialog = await shareDialog(page);
    await expect(linkField(dialog)).toHaveValue(first.url);

    // The tab doesn't see the page gone: when it next looks, another page has the name.
    const release = await hold(page, `/p/${name}/data`);
    await deletePage(name, first.id);
    await visitsPage("Another page", name);
    await send(name, { n: 77 });
    const second = await share(name);

    await dialog.getByRole("button", { name: "New link" }).click();
    await expect(dialog).toContainText("isn't the page you were looking at");
    // No link at all: least of all the one that opens the other page. (Counted, not read
    // with evaluateAll: on a locator inside the dialog that matches nothing, that call
    // crashes the tab in Playwright's Firefox, though the page itself is fine.)
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    await expect(dialog).not.toContainText(second.token);
    await expect(
      dialog.getByRole("button", { name: /^(Create link|New link|Stop sharing)$/ }),
    ).toHaveCount(0);
    // The other page keeps its link.
    expect((await sharing(name)).body.url).toBe(second.url);
    release();
    await expect(visits(page, 77)).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });

  test("Delete, confirmed in a dialog opened before the page was deleted and made again, leaves the new page alone", async ({
    page,
  }) => {
    const title = unique("The first page");
    const name = await visitsPage(title);
    await page.goto(`/p/${name}`);
    await expect(visits(page, SAMPLE)).toBeVisible();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: `Delete “${title}”?` });
    await expect(dialog).toBeVisible();

    const release = await hold(page, `/p/${name}/data`);
    await deletePage(name, await pageId(name));
    await visitsPage("Another page", name);
    await send(name, { n: 77 });

    const answered = page.waitForResponse((r) => r.url() === `${hubURL}/p/${name}/delete`);
    await dialog.getByRole("button", { name: "Delete this page" }).click();
    expect((await answered).status()).toBe(400);
    await expect(dialog).toContainText("isn't the page you were looking at");
    // The first page was gone already. The one made since isn't this dialog's to delete.
    const kept = await getPage(name);
    expect(kept.status).toBe(200);
    expect(kept.body).toMatchObject({ title: "Another page", data: { n: 77 } });
    // The tab learns of it and starts again on the new page, the old dialog gone with it.
    release();
    await expect(visits(page, 77)).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Another page" })).toBeVisible();
  });
});
