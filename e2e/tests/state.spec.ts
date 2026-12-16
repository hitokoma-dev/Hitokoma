// What a page keeps for its owner (usePageState): the ticks on a list, the items added to
// it. The hub keeps it, so it survives a reload and shows in the owner's other tabs, and to
// anyone the page is shared with if the owner chooses; a visitor's own changes stay on
// their screen. (That a page can't save anything by itself is in escape.spec.ts.)
import { expect, type Page, test } from "@playwright/test";
import { getPage, updatePage } from "./api";
import { createPage } from "./escape-helpers";
import { nobody, send, share, showState } from "./share-helpers";

const items = { items: ["oats", "milk"] };

/** The page's checkbox for an item. */
const box = (page: Page, item: string) =>
  page.frameLocator("iframe").getByRole("checkbox", { name: item });

/**
 * Waits for this tab's next save of the page's state to be kept. Call it before the action
 * that saves: the first save goes out at once, and can be answered before the action returns.
 */
const saved = (page: Page, name: string) =>
  page.waitForResponse(
    (r) =>
      r.request().method() === "POST" && new URL(r.url()).pathname === `/p/${name}/state` && r.ok(),
  );

/** Every time this tab fetches a shared page's data: what it does when its stream says so. */
function fetches(page: Page, name: string): string[] {
  const asked: string[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname === `/shared/${name}/data`) asked.push(r.url());
  });
  return asked;
}

/** Every save this tab asks the hub for. */
function saves(page: Page): string[] {
  const asked: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && new URL(r.url()).pathname.endsWith("/state")) asked.push(r.url());
  });
  return asked;
}

test("what the owner does on a page is kept: across a reload, and in their other tabs", async ({
  page,
  context,
}) => {
  const name = await createPage("state.tsx", items);
  await page.goto(`/p/${name}`);
  const oatsSaved = saved(page, name);
  await box(page, "oats").check();
  await oatsSaved;
  const frame = page.frameLocator("iframe");
  const field = frame.getByLabel("New item");
  await field.fill("bread");
  const breadSaved = saved(page, name);
  await field.press("Enter");
  await breadSaved;
  await expect(box(page, "bread")).not.toBeChecked();

  // The agent sees it, written by the page and kept exactly.
  const { body } = await getPage(name);
  expect(body.state).toEqual({ ticked: ["oats"], added: ["bread"] });
  expect(body.state_saved_at).toBeTruthy();

  // Another tab opens with it, and a change there reaches this one, as it's made.
  const other = await context.newPage();
  await other.goto(`/p/${name}`);
  await expect(box(other, "oats")).toBeChecked();
  await expect(box(other, "bread")).toBeVisible();
  const milkSaved = saved(other, name);
  await box(other, "milk").check();
  await milkSaved;
  await expect(box(page, "milk")).toBeChecked();
  // A save hands the page nothing it hadn't: its data went in once.
  await expect(frame.getByTestId("handed")).toHaveText("handed its data 1");

  await page.reload();
  await expect(box(page, "oats")).toBeChecked();
  await expect(box(page, "milk")).toBeChecked();
  await expect(box(page, "bread")).not.toBeChecked();
});

test("a visitor of a link that shows the owner's state sees their changes as they're made, and keeps nothing of their own", async ({
  page,
  browser,
}) => {
  const name = await createPage("state.tsx", items);
  await send(name, items);
  const link = await share(name, "on", true);
  await page.goto(`/p/${name}`);
  const oatsSaved = saved(page, name);
  await box(page, "oats").check();
  await oatsSaved;

  const context = await browser.newContext({ storageState: nobody });
  try {
    const visitor = await context.newPage();
    const asked = saves(visitor);
    await visitor.goto(link.url);
    await expect(box(visitor, "oats")).toBeChecked();
    const milkSaved = saved(page, name);
    await box(page, "milk").check();
    await milkSaved;
    await expect(box(visitor, "milk")).toBeChecked();

    // Their own tick shows on their screen and goes nowhere.
    await box(visitor, "oats").uncheck();
    await expect(box(visitor, "oats")).not.toBeChecked();
    await visitor.waitForTimeout(1500);
    expect(asked).toEqual([]);
    expect((await getPage(name)).body.state).toEqual({ ticked: ["oats", "milk"] });
    await expect(box(page, "oats")).toBeChecked();
  } finally {
    await context.close();
  }
});

// The visitor's tab runs the same scripts a tab opened before this choice existed ran: none
// of them changed. What changed is what the hub tells it, so this is also what an old tab
// does.
test("a new link shows a visitor nothing of what the owner did, and an open tab follows the owner's choice", async ({
  page,
  browser,
}) => {
  const name = await createPage("state.tsx", items);
  await send(name, items);
  await page.goto(`/p/${name}`);
  let kept = saved(page, name);
  await box(page, "oats").check();
  await kept;
  const link = await share(name);

  const context = await browser.newContext({ storageState: nobody });
  try {
    const visitor = await context.newPage();
    const fetched = fetches(visitor, name);
    await visitor.goto(link.url);
    await expect(box(visitor, "milk")).toBeVisible();
    await expect(box(visitor, "oats")).not.toBeChecked();
    await box(visitor, "milk").check(); // their own, on their screen

    // The owner keeps working. The visitor's tab hears nothing of it, not even that it
    // happened, and what they did on their screen stays.
    const before = fetched.length;
    kept = saved(page, name);
    await box(page, "milk").check();
    await kept;
    kept = saved(page, name);
    await box(page, "milk").uncheck();
    await kept;
    await visitor.waitForTimeout(1500);
    expect(fetched.length).toBe(before);
    await expect(box(visitor, "milk")).toBeChecked();
    await expect(box(visitor, "oats")).not.toBeChecked();

    // Shown: the open tab takes the owner's state at once, and each change after it.
    await showState(name, true);
    await expect(box(visitor, "oats")).toBeChecked();
    await expect(box(visitor, "milk")).not.toBeChecked();
    kept = saved(page, name);
    await box(page, "milk").check();
    await kept;
    await expect(box(visitor, "milk")).toBeChecked();

    // Hidden again: the open tab clears it, and new data still arrives.
    await showState(name, false);
    await expect(box(visitor, "oats")).not.toBeChecked();
    await expect(box(visitor, "milk")).not.toBeChecked();
    await send(name, { items: ["oats", "milk", "tea"] });
    await expect(box(visitor, "tea")).toBeVisible();
    await expect(box(visitor, "oats")).not.toBeChecked();
    const view = await visitor.evaluate(
      async (path) => (await fetch(path, { headers: { Accept: "application/json" } })).text(),
      `/shared/${name}/data`,
    );
    expect(view).not.toContain("ticked");
    // The owner's own tab kept all of it.
    await expect(box(page, "oats")).toBeChecked();
    await expect(box(page, "milk")).toBeChecked();
  } finally {
    await context.close();
  }
});

test("a visitor of a page that waits for data gets nothing of what its owner did", async ({
  page,
  browser,
}) => {
  const name = await createPage("state.tsx", items);
  const link = await share(name, "on", true); // shown: it's the waiting that hides it
  await page.goto(`/p/${name}`);
  const oatsSaved = saved(page, name);
  await box(page, "oats").check(); // on the sample
  await oatsSaved;
  expect((await getPage(name)).body.state).toEqual({ ticked: ["oats"] });

  const context = await browser.newContext({ storageState: nobody });
  try {
    const visitor = await context.newPage();
    await visitor.goto(link.url);
    await expect(
      visitor.frameLocator("iframe").getByText("Waiting for the first data"),
    ).toBeVisible();
    const view = await visitor.evaluate(
      async (path) => (await fetch(path, { headers: { Accept: "application/json" } })).text(),
      `/shared/${name}/data`,
    );
    expect(view).not.toContain("ticked");
    expect(JSON.parse(view)).not.toHaveProperty("state");
    expect(JSON.parse(view)).not.toHaveProperty("state_rev");
  } finally {
    await context.close();
  }
});

test("an edit that clears what the page kept starts it again from its defaults", async ({
  page,
}) => {
  const name = await createPage("state.tsx", items);
  await page.goto(`/p/${name}`);
  const oatsSaved = saved(page, name);
  await box(page, "oats").check();
  await oatsSaved;
  const { status } = await updatePage(name, { base_revision: 1, clear_state: true });
  expect(status).toBe(200);
  await expect(box(page, "oats")).not.toBeChecked();
  expect((await getPage(name)).body.state).toBeUndefined();
});
