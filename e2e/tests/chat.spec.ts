// The owner's conversation with a page's agent: the chat beside the page, where they type,
// and the page's answer buttons, each of which sends a fixed answer once the owner confirms
// it in the hub's own dialog. The agent's part goes through the HTTP API with the hub's key
// (./api.ts), as its code would, and at the end through the Python package itself. A
// visitor with a share link gets none of it. What a hostile page can do with answers is in
// escape.spec.ts. Every test makes pages of its own.
import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test as base, expect, type Locator, type Page, type Route } from "@playwright/test";
import { attackerURL } from "../attacker";
import { hubURL } from "../hub";
import { collect, collecting, getPage, pollMessages, pushData, reply } from "./api";
import {
  answerSent,
  answersPage,
  askButton,
  chatBox,
  chatOpened,
  conversation,
  incidentButton,
  incidents,
  isChat,
  openChat,
  ownerSends,
  pageAsks,
  remadeUnder,
  type Sent,
  say,
  sealed,
  sendDialog,
  setHidden,
  shown,
  stored,
} from "./chat-helpers";
import { WAIT_MS } from "./escape-helpers";
import { deletePage, nobody, openLink, pageId, send, share } from "./share-helpers";
import { example, needsUV, python, sdk } from "./uv";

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

type Marked = { sameTab?: boolean };

/** Marks the tab, and returns a check of the mark: a reload loses it. */
async function mark(page: Page) {
  await page.evaluate(() => {
    (window as unknown as Marked).sameTab = true;
  });
  return () => page.evaluate(() => (window as unknown as Marked).sameTab === true);
}

const messagesOf = (name: string) => (url: URL) => url.pathname === `/p/${name}/messages`;

/**
 * Writes the README's pictures of the page this tab shows, light and dark, into a folder:
 * the chat beside the rows it's about (chat.png, chat-dark.png), then the page by itself
 * (page.png, page-dark.png). The README shows a picture about 840 px wide, and text in a
 * wider one arrives too small to read, so each is as narrow as its layout allows.
 */
async function pictures(page: Page, folder: string) {
  mkdirSync(folder, { recursive: true });
  const frame = page.frameLocator("iframe");
  const both = async (name: string, of: Page | Locator) => {
    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: "reduce" });
      // The hub's logo for this scheme has loaded, the page's chart is drawn, and both
      // documents have their fonts.
      await expect
        .poll(() =>
          page
            .locator(".logo img")
            .evaluate((img: HTMLImageElement) => (img.naturalWidth > 0 ? img.currentSrc : "")),
        )
        .toMatch(scheme === "dark" ? /logo-dark\.svg$/ : /logo\.svg$/);
      await expect(frame.locator(".recharts-surface").first()).toBeVisible();
      await page.evaluate(() => document.fonts.ready.then(() => true));
      await frame.locator("body").evaluate(() => document.fonts.ready.then(() => true));
      await page.mouse.move(0, 0);
      // The chart redraws after the window changes size, so a picture is kept once two
      // in a row are the same.
      let shot = await of.screenshot({ animations: "disabled" });
      await expect
        .poll(async () => {
          const last = shot;
          shot = await of.screenshot({ animations: "disabled" });
          return shot.equals(last);
        })
        .toBe(true);
      writeFileSync(resolve(folder, `${name}${scheme === "dark" ? "-dark" : ""}.png`), shot);
    }
  };
  // The chat beside the rows it's about: at 1120 wide a row still fits on one line.
  await page.setViewportSize({ width: 1120, height: 650 });
  await frame.getByRole("heading", { name: "SEV1", exact: true }).evaluate((heading) => {
    heading.closest("section")?.scrollIntoView();
    scrollBy(0, -16);
  });
  await both("chat", page.locator("#page"));
  // The page by itself: 1010 is just wide enough for the chart to sit beside the breakdown.
  await page.locator("#chat").getByRole("button", { name: "Close" }).click();
  await page.setViewportSize({ width: 1010, height: 900 });
  await frame.locator("body").evaluate(() => scrollTo(0, 0));
  await both("page", page);
}

/** Every message this tab posts to the hub from now on, as the hub is sent it. */
function posts(page: Page, name: string): Sent[] {
  const sent: Sent[] = [];
  page.on("request", (r) => {
    if (isChat(name, "POST")(r)) sent.push(r.postDataJSON());
  });
  return sent;
}

/** Stands between this tab and the hub for the tab's next post, and no other. */
async function nextPost(page: Page, name: string, handle: (route: Route) => Promise<unknown>) {
  let first = true;
  await page.route(messagesOf(name), async (route) => {
    if (route.request().method() !== "POST" || !first) return route.continue();
    first = false;
    await handle(route);
  });
}

/**
 * The post arrives without the owner's sign-in, as it would once the sign-in had run out,
 * and the tab gets what the hub answers to that. The sign-in itself is left alone.
 */
async function withoutSignIn(route: Route) {
  const res = await fetch(route.request().url(), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: route.request().postData(),
  });
  await route.fulfill({
    status: res.status,
    contentType: "application/json",
    body: await res.text(),
  });
}

/** The hub takes the post, and its answer is lost on the way back to the tab. */
async function answerLost(route: Route) {
  await route.fetch();
  await route.abort();
}

/**
 * Holds back this tab's posts, before they reach the hub, until release is called. held
 * resolves when the first one is waiting.
 */
async function holdPosts(page: Page, name: string) {
  let release: () => void = () => {};
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  let caught: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    caught = resolve;
  });
  await page.route(messagesOf(name), async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    caught();
    await released;
    await route.continue();
  });
  return { held, release };
}

test.describe("the owner's chat", () => {
  test("an assistant subscribed to page_message is listening while it polls, and is woken by the owner's message", async ({
    page,
  }) => {
    test.slow(); // it waits out the quarter of a minute an agent that stopped still counts as there
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await expect(
      panel.getByText("No agent answers questions here yet", { exact: true }),
    ).toBeVisible();

    // Subscribed, its client polls every few seconds. The first poll starts from now, and
    // from the second the agent counts as listening: one poll may be a client looking once.
    let { cursor, events } = await pollMessages(name);
    expect(events).toEqual([]);
    ({ cursor, events } = await pollMessages(name, cursor));
    expect(events).toEqual([]);
    await expect(panel.getByText("Online: an agent is listening", { exact: true })).toBeVisible();

    // The owner writes: the next poll names the message, never what it says.
    await say(page, "Is the checkout incident closed?");
    ({ cursor, events } = await pollMessages(name, cursor));
    expect(events).toHaveLength(1);
    expect(events[0].data.page).toBe(name);
    expect(JSON.stringify(events)).not.toContain("checkout incident");

    // Woken, the assistant collects the message and replies, as the event tells it to.
    const [question] = await collect(name);
    expect(question.id).toBe(events[0].data.message_id);
    expect((await reply(question.id, "Closed an hour ago.")).status).toBe(201);
    await expect(panel.getByText("Closed an hour ago.", { exact: true })).toBeVisible();
    ({ events } = await pollMessages(name, cursor));
    expect(events).toEqual([]);

    // It stops polling: a quarter of a minute on, it answers when it next runs.
    await expect(
      panel.getByText("Answers questions when it next runs", { exact: true }),
    ).toBeVisible({ timeout: 25_000 });
  });

  test("a question typed in the chat reaches the agent, and its reply shows in the open chat with no reload", async ({
    page,
  }) => {
    test.slow(); // it waits out the quarter of a minute an agent that stopped still counts as there
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const stillTheTab = await mark(page);
    const panel = await openChat(page);
    const status = panel.getByRole("status");

    // No agent's code has ever asked for this page's messages: the chat says so, and how.
    await expect(
      panel.getByText("No agent answers questions here yet", { exact: true }),
    ).toBeVisible();
    await expect(panel.getByRole("listitem")).toContainText(
      `for msg in hub.page("${name}").listen():`,
    );
    await expect(status).toBeHidden();

    // An agent's code starts waiting for messages. While it waits, it's online.
    const started = Date.now();
    const waiting = collect(name, { wait: 30 });
    await expect(panel.getByText("Online: an agent is listening", { exact: true })).toBeVisible();

    // Two lines: Shift+Enter makes the second, Enter sends.
    await chatBox(page).fill("Which incident is oldest?");
    await chatBox(page).press("Shift+Enter");
    await chatBox(page).pressSequentially("And who has it?");
    await expect(chatBox(page)).toHaveValue("Which incident is oldest?\nAnd who has it?");
    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");

    // The message woke the agent: it didn't wait out its half minute.
    const [question] = await waiting;
    expect(Date.now() - started).toBeLessThan(15_000);
    expect(question).toMatchObject({
      page: name,
      page_title: "Open incidents",
      text: "Which incident is oldest?\nAnd who has it?",
      history: [],
    });
    expect(question.action).toBeUndefined();
    // The agent holds the message now, and the chat says it's at work.
    await expect(status).toHaveText("e2e is answering…");

    expect((await reply(question.id, "INC-2038, open since Friday. Dana has it.")).status).toBe(
      201,
    );
    await expect(panel.getByText("INC-2038, open since Friday. Dana has it.")).toBeVisible();
    await expect
      .poll(() => shown(page))
      .toEqual([
        { from: "you", says: "Which incident is oldest?\nAnd who has it?" },
        { from: "agent", says: "INC-2038, open since Friday. Dana has it." },
      ]);
    await expect(status).toBeHidden();
    expect(await stillTheTab()).toBe(true);

    // The agent's code has stopped asking. For a moment it still counts as there, and a
    // message sent then waits for it.
    await say(page, "And the newest?");
    await expect(status).toHaveText("Waiting for e2e…");
    // A quarter of a minute on, it's an agent that answers when it next runs.
    await expect(
      panel.getByText("Answers questions when it next runs", { exact: true }),
    ).toBeVisible({
      timeout: 25_000,
    });
    await expect(status).toHaveText("Sent. e2e answers when it next runs.");

    // Its next run asks once, without waiting: that isn't being online.
    const [next] = await collect(name);
    expect(next.text).toBe("And the newest?");
    // It's handed the conversation so far with the message.
    expect(next.history.map((h) => `${h.from}: ${h.text}`)).toEqual([
      "owner: Which incident is oldest?\nAnd who has it?",
      "agent: INC-2038, open since Friday. Dana has it.",
    ]);
    expect(next.history[1].reply_to).toBe(question.id);
    await expect(status).toHaveText("e2e is answering…");
    expect((await reply(next.id, "INC-2041.")).status).toBe(201);
    await expect(panel.getByText("INC-2041.", { exact: true })).toBeVisible();
    await expect(status).toBeHidden();
    await expect(
      panel.getByText("Answers questions when it next runs", { exact: true }),
    ).toBeVisible();
    expect(await stillTheTab()).toBe(true);
  });

  test("replies that arrive while the chat is closed are counted on its button, and opening it clears the count", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await expect(askButton(page)).toHaveAttribute("aria-expanded", "true");
    await say(page, "Anything new?");
    // Nothing has collected this page's messages yet: the owner can write, and is told when
    // it will be answered.
    await expect(panel.getByRole("status")).toHaveText(
      "Sent. It's answered once the agent's code collects this page's messages.",
    );
    await say(page, "And since Friday?");
    await chatBox(page).fill("a draft for later");
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(panel).toBeHidden();
    await expect(askButton(page)).toBeFocused();
    await expect(askButton(page)).toHaveAttribute("aria-expanded", "false");
    await expect(askButton(page)).toHaveText("Ask e2e");

    const [first, second] = await collect(name);
    expect((await reply(first.id, "Nothing today.")).status).toBe(201);
    expect((await reply(second.id, "Two since Friday.")).status).toBe(201);
    // Closed, the chat asks the hub four times a minute: the count comes with its next look.
    await expect(askButton(page)).toHaveText("Ask e2e · 2 new", { timeout: 20_000 });

    await askButton(page).click();
    await expect(panel).toBeVisible();
    await expect(askButton(page)).toHaveText("Ask e2e");
    // The first reply isn't right under its question, so it says which one it answers.
    await expect
      .poll(() => shown(page))
      .toEqual([
        { from: "you", says: "Anything new?" },
        { from: "you", says: "And since Friday?" },
        { from: "agent", says: "Nothing today.", quotes: "Anything new?" },
        { from: "agent", says: "Two since Friday." },
      ]);
    await expect(chatBox(page)).toHaveValue("a draft for later");
    // Closed again, what was read isn't new again.
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(askButton(page)).toHaveText("Ask e2e");
  });

  // A reply's id can come before the id of a message the owner sent after it: the reply was
  // stored first, and the chat hadn't looked yet. Here that message is a button's answer,
  // sent while the chat is closed. The reply is no less new for it.
  test("a reply that came in while the chat was closed is still counted when the owner's own answer follows it", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await say(page, "First question");
    const [question] = await collect(name);
    // The chat has read through the question: its next look asks for what came after it.
    await page.waitForRequest(
      (r) => isChat(name, "GET")(r) && r.url().endsWith(`after=${question.id}`),
    );
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(askButton(page)).toHaveText("Ask e2e");

    // The reply arrives. Before the closed chat's next look, the owner presses a button.
    expect((await reply(question.id, "First answer")).status).toBe(201);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    expect(await stored(name)).toEqual([
      "you: First question",
      "agent: First answer",
      "you: acknowledge INC-2041",
    ]);

    // At the latest with the closed chat's next look, a quarter of a minute after it closed.
    await expect(askButton(page)).toHaveText("Ask e2e · 1 new", { timeout: 17_000 });
  });

  test("the chat asks the hub every few seconds while it's open, seldom while it's closed, and never from a hidden tab", async ({
    page,
  }) => {
    const name = await answersPage();
    const looks: number[] = [];
    page.on("request", (r) => {
      if (isChat(name, "GET")(r)) looks.push(Date.now());
    });
    const since = (from: number) => looks.filter((at) => at >= from).length;
    await page.goto(`/p/${name}`);
    await expect(incidentButton(page, "Checkout errors")).toBeVisible();

    // Open: at once, then every three seconds.
    let from = Date.now();
    const panel = await openChat(page);
    await page.waitForTimeout(7000);
    expect(since(from)).toBeGreaterThanOrEqual(2);
    expect(since(from)).toBeLessThanOrEqual(4);

    // Nobody is looking at a hidden tab, so it asks nothing; shown again, it asks at once.
    await setHidden(page, true);
    await page.waitForTimeout(500); // a look that was on its way
    from = Date.now();
    await page.waitForTimeout(4000);
    expect(since(from)).toBe(0);
    await setHidden(page, false);
    await expect.poll(() => since(from)).toBeGreaterThanOrEqual(1);

    // Closed: four times a minute, so not within these seconds.
    await panel.getByRole("button", { name: "Close" }).click();
    await page.waitForTimeout(500);
    from = Date.now();
    await page.waitForTimeout(6000);
    expect(since(from)).toBe(0);
  });

  test("two questions answered in the other order: the second reply quotes its question", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await say(page, "Which incident is oldest?");
    await say(page, "How many are open?");
    const [oldest, count] = await collect(name, { wait: 5 });
    expect([oldest.text, count.text]).toEqual(["Which incident is oldest?", "How many are open?"]);
    // The second question first.
    expect((await reply(count.id, "Two.")).status).toBe(201);
    await expect(panel.getByText("Two.", { exact: true })).toBeVisible();
    // Right under its question, a reply needs no more.
    expect(await shown(page)).toEqual([
      { from: "you", says: "Which incident is oldest?" },
      { from: "you", says: "How many are open?" },
      { from: "agent", says: "Two." },
    ]);
    expect((await reply(oldest.id, "INC-2038.")).status).toBe(201);
    await expect(panel.getByText("INC-2038.", { exact: true })).toBeVisible();
    expect(await shown(page)).toEqual([
      { from: "you", says: "Which incident is oldest?" },
      { from: "you", says: "How many are open?" },
      { from: "agent", says: "Two." },
      { from: "agent", says: "INC-2038.", quotes: "Which incident is oldest?" },
    ]);
  });

  test("a send the hub refuses keeps the text and says why in the hub's words, and sent again it's stored once", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    const sent = posts(page, name);
    await nextPost(page, name, withoutSignIn);

    await chatBox(page).fill("Is checkout still failing?");
    await chatBox(page).press("Enter");
    await expect(panel.getByRole("alert")).toHaveText("sign in to write to this page's agent");
    // Nothing went, nothing shows as if it had, and nothing typed is lost.
    await expect(chatBox(page)).toHaveValue("Is checkout still failing?");
    await expect(panel.getByRole("button", { name: "Send" })).toBeEnabled();
    expect(await shown(page)).toEqual([]);
    expect(await stored(name)).toEqual([]);

    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");
    await expect(panel.getByRole("alert")).toHaveCount(0);
    await expect
      .poll(() => shown(page))
      .toEqual([{ from: "you", says: "Is checkout still failing?" }]);
    expect(await stored(name)).toEqual(["you: Is checkout still failing?"]);
    // The second try was the first one again: the same message, by its key.
    expect(sent).toHaveLength(2);
    expect(sent[1]).toEqual(sent[0]);
  });

  test("a send whose answer is lost on the way back is stored once, however it's sent again", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    const sent = posts(page, name);
    await nextPost(page, name, answerLost);

    await chatBox(page).fill("Is checkout still failing?");
    await chatBox(page).press("Enter");
    // The owner can't know it went: they're told to try again, with the text still there.
    await expect(panel.getByRole("alert")).toHaveText("Can't reach the hub. Try again.");
    await expect(chatBox(page)).toHaveValue("Is checkout still failing?");
    expect(await stored(name)).toEqual(["you: Is checkout still failing?"]);

    // Twice more, the second as fast as the first's answer allows.
    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");
    await expect(panel.getByRole("alert")).toHaveCount(0);
    await chatBox(page).fill("Is checkout still failing?");
    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");

    // The retry was the same message, and is there once. Typed again afterwards, the same
    // words are a new message: the owner meant to say it twice.
    expect(sent.map((s) => s.key)).toEqual([sent[0].key, sent[0].key, sent[2].key]);
    expect(sent[2].key).not.toBe(sent[0].key);
    await expect
      .poll(() => shown(page))
      .toEqual([
        { from: "you", says: "Is checkout still failing?" },
        { from: "you", says: "Is checkout still failing?" },
      ]);
    expect(await stored(name)).toEqual([
      "you: Is checkout still failing?",
      "you: Is checkout still failing?",
    ]);
    // The agent is handed two messages, not three.
    expect((await collect(name)).map((m) => m.text)).toEqual([
      "Is checkout still failing?",
      "Is checkout still failing?",
    ]);
  });

  test("text typed while a send is on its way isn't lost, and Enter then sends nothing twice", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    const sent = posts(page, name);
    const { held, release } = await holdPosts(page, name);

    await chatBox(page).fill("The first thought");
    await chatBox(page).press("Enter");
    await held;
    await expect(panel.getByRole("button", { name: "Send" })).toBeDisabled();
    // The owner goes on typing, and presses Enter before the first has gone.
    await chatBox(page).fill("The second thought");
    await chatBox(page).press("Enter");
    await page.waitForTimeout(300);
    await expect(chatBox(page)).toHaveValue("The second thought");
    expect(sent.map((s) => s.text)).toEqual(["The first thought"]);

    release();
    await expect(
      panel.getByRole("listitem").filter({ hasText: "The first thought" }),
    ).toBeVisible();
    await expect(panel.getByRole("button", { name: "Send" })).toBeEnabled();
    await expect(chatBox(page)).toHaveValue("The second thought");
    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");
    await expect
      .poll(() => shown(page))
      .toEqual([
        { from: "you", says: "The first thought" },
        { from: "you", says: "The second thought" },
      ]);
    expect(await stored(name)).toEqual(["you: The first thought", "you: The second thought"]);
  });

  test("the limit counts characters: 4,000 emoji send, 4,001 are refused, and nothing is cut short", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    const sent = posts(page, name);
    // An emoji is one character and two of the units a script's length counts.
    const emoji = (n: number) => "🙂".repeat(n);

    // Nothing, or only spaces, isn't a message: Enter sends nothing, here or past the box.
    await chatBox(page).press("Enter");
    await chatBox(page).fill("  \n ");
    await chatBox(page).press("Enter");
    expect((await ownerSends(name, { text: "  \n " })).body.error).toBe("the message is empty");
    await chatBox(page).fill(emoji(4001));
    await chatBox(page).press("Enter");
    await expect(panel.getByRole("alert")).toHaveText(
      "That's over 4000 characters. Shorten it and send again.",
    );
    // Not sent, not shortened for the owner, and all still in the box.
    expect(await chatBox(page).inputValue()).toBe(emoji(4001));
    expect(sent).toEqual([]);
    expect(await stored(name)).toEqual([]);
    // The hub holds the same line, for anything that doesn't come through the box.
    const direct = await ownerSends(name, { text: emoji(4001) });
    expect(direct.status).toBe(400);
    expect(direct.body.error).toBe("the message is over 4000 characters");

    await chatBox(page).fill(emoji(4000));
    await chatBox(page).press("Enter");
    await expect(chatBox(page)).toHaveValue("");
    await expect(panel.getByRole("alert")).toHaveCount(0);
    // Whole in the chat, in the hub and in what the agent is handed.
    await expect.poll(() => shown(page)).toEqual([{ from: "you", says: emoji(4000) }]);
    expect(await stored(name)).toEqual([`you: ${emoji(4000)}`]);
    expect((await collect(name)).map((m) => m.text)).toEqual([emoji(4000)]);
  });

  // The chat shows the owner's message the moment the hub takes it, and reads on from the
  // last message a look at the hub gave it. A reply stored just before the owner's message
  // has the lower id, and a chat that read on from its own message's id would never be
  // given it. Here the test stands between the chat and the hub: the reply is stored while
  // the owner's second message is on its way, and no look in between brings it.
  test("a reply that took the id just before the owner's own message still shows", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    await openChat(page);
    await say(page, "First question");
    const [first] = await collect(name);
    await page.waitForRequest(
      (r) => isChat(name, "GET")(r) && r.url().endsWith(`after=${first.id}`),
    );

    let onItsWay = false;
    let looking = 0;
    await page.route(messagesOf(name), async (route) => {
      if (route.request().method() === "GET") {
        // A look made while the message is on its way never arrives: the chat looks again.
        if (onItsWay) return route.abort();
        looking++;
        try {
          await route.fulfill({ response: await route.fetch() });
        } finally {
          looking--;
        }
        return;
      }
      onItsWay = true;
      while (looking > 0) await new Promise((resolve) => setTimeout(resolve, 10));
      expect((await reply(first.id, "First answer")).status).toBe(201);
      await route.fulfill({ response: await route.fetch() });
      onItsWay = false;
    });
    await say(page, "Second question");

    await expect
      .poll(() => shown(page), { timeout: 10_000 })
      .toEqual([
        { from: "you", says: "First question" },
        { from: "agent", says: "First answer" },
        { from: "you", says: "Second question" },
      ]);
    // The control: the reply's id is the lower, and asked for what came after the owner's
    // own message, the hub gives nothing of it.
    const all = (await conversation(name)).messages;
    expect(all.map((m) => m.text)).toEqual(["First question", "First answer", "Second question"]);
    expect((await conversation(name, { after: all[2].id })).messages).toEqual([]);
    expect((await conversation(name, { after: all[0].id })).messages).toEqual(all.slice(1));
  });

  // The chat's requests name the page by its hidden id, so nothing meant for a page reaches
  // the page that took its name.
  test("a tab left open while the page is deleted and made again: none of the old conversation shows, and a message goes to the new page only", async ({
    page,
  }) => {
    const name = await answersPage({ title: "The first page" });
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await say(page, "A question for the first page");
    const [question] = await collect(name);
    expect((await reply(question.id, "The first page's answer")).status).toBe(201);
    await expect(panel.getByText("The first page's answer")).toBeVisible();

    const refused: string[] = [];
    const { old } = await remadeUnder(page, name, "Another page", async () => {
      // A message typed for the first page, sent before the tab has seen the change, and
      // then sent again: both name the first page, and the hub refuses both.
      for (const _ of ["the send", "the retry"]) {
        const answer = page.waitForResponse((r) => isChat(name, "POST")(r.request()));
        await chatBox(page).fill("A draft for the first page");
        await chatBox(page).press("Enter");
        const res = await answer;
        refused.push(`${res.status()}: ${(await res.json()).error}`);
      }
      expect(await stored(name)).toEqual([]);
    });
    expect(refused).toEqual([
      expect.stringMatching(/^400: this isn't the page you were looking at/),
      expect.stringMatching(/^400: this isn't the page you were looking at/),
    ]);

    // The chat is the new page's, and empty: the old conversation is nowhere on screen.
    await chatOpened(page);
    await expect.poll(() => shown(page)).toEqual([]);
    await expect(page.locator("body")).not.toContainText("A question for the first page");
    await expect(page.locator("body")).not.toContainText("The first page's answer");
    expect(await stored(name)).toEqual([]);

    await say(page, "A question for the new page");
    expect(await stored(name)).toEqual(["you: A question for the new page"]);
    // The agent is handed that message alone, with no history from the page before.
    const got = await collect(name);
    expect(got.map((m) => m.text)).toEqual(["A question for the new page"]);
    expect(got[0].history).toEqual([]);
    // The first page's conversation went with it: asked for by its id, there's no such page.
    const gone = await page.request.get(`/p/${name}/messages?id=${old}`);
    expect(gone.status()).toBe(400);
    expect(await gone.text()).not.toContain("first page's answer");
    // And a reply to its question has nowhere to go.
    expect((await reply(question.id, "Too late")).status).toBe(404);
  });

  test("each page has a conversation of its own: nothing said on one shows on another", async ({
    page,
    context,
  }) => {
    const one = await answersPage({ title: "Page one" });
    const two = await answersPage({ title: "Page two" });
    const other = await context.newPage();
    await page.goto(`/p/${one}`);
    await openChat(page);
    await other.goto(`/p/${two}`);
    await chatOpened(other);
    await say(page, "For page one");
    await say(other, "For page two");

    // The agent asks for one page's messages, and is handed that page's alone.
    const forOne = await collect(one);
    expect(forOne).toMatchObject([{ page: one, page_title: "Page one", text: "For page one" }]);
    const forTwo = await collect(two);
    expect(forTwo).toMatchObject([{ page: two, page_title: "Page two", text: "For page two" }]);
    const replied = await reply(forTwo[0].id, "From page two's agent");
    expect(replied.body.page).toBe(two);
    await expect
      .poll(() => shown(other), { timeout: 10_000 })
      .toEqual([
        { from: "you", says: "For page two" },
        { from: "agent", says: "From page two's agent" },
      ]);

    // A request that names one page by its address and the other by its hidden id is for
    // neither: the hub refuses it, to write or to read.
    const crossed = await ownerSends(one, { id: await pageId(two), text: "Crossed" });
    expect(crossed.status).toBe(400);
    expect(crossed.body.error).toContain("this isn't the page you were looking at");
    const read = await page.request.get(`/p/${one}/messages?id=${await pageId(two)}`);
    expect(read.status()).toBe(400);
    expect(await read.text()).not.toContain("page two");

    // A round of the chat's looks later, page one still has only its own.
    await page.waitForTimeout(3500);
    expect(await shown(page)).toEqual([{ from: "you", says: "For page one" }]);
    expect(await stored(one)).toEqual(["you: For page one"]);
    expect(await stored(two)).toEqual(["you: For page two", "agent: From page two's agent"]);
  });

  // The chat and the hub's dialog are part of the hub's own page, where a script would run
  // with the owner's sign-in. What the owner, the agent and the page's data say there is
  // only ever text.
  test("what's said is shown as the text it is: markup in a message, a reply or an answer's item does nothing", async ({
    page,
  }) => {
    const markup = `<img src=x onerror="window.pwned=1"><script>window.pwned=1</script><a href="https://source.test/">a link</a>`;
    const name = await answersPage({
      data: { incidents: [{ id: markup, title: "Checkout errors" }] },
    });
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await say(page, markup);
    const [typed] = await collect(name);
    expect(typed.text).toBe(markup);
    expect((await reply(typed.id, `You said ${markup}`)).status).toBe(201);
    await expect(panel.getByText(`You said ${markup}`)).toBeVisible();

    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await expect(sendDialog(page).getByRole("definition")).toHaveText(["acknowledge", markup]);
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    await say(page, "And then?");
    const [pressed] = await collect(name, { action: "acknowledge" });
    expect(pressed.item).toBe(markup);
    expect((await reply(pressed.id, "Done.")).status).toBe(201);
    await expect
      .poll(() => shown(page), { timeout: 10_000 })
      .toEqual([
        { from: "you", says: markup },
        { from: "agent", says: `You said ${markup}` },
        { from: "you", says: `acknowledge · ${markup}` },
        { from: "you", says: "And then?" },
        { from: "agent", says: "Done.", quotes: `acknowledge · ${markup}` },
      ]);
    // None of it became an element of the hub's page, and none of it ran.
    await expect(page.locator("#chat img, #chat script, #chat a, dialog img")).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as { pwned?: number }).pwned)).toBe(
      undefined,
    );
  });

  // Another site, in the browser that holds the owner's session. On this machine it shares
  // the hub's host name, so the browser counts it as the same site and sends the session
  // along: only the hub's own check of where a request comes from stands in the way.
  test("another site open in the owner's browser can't write to a page's agent, press its buttons or read what was said", async ({
    page,
  }) => {
    const name = await answersPage();
    const id = await pageId(name);
    const secret = `said-${randomUUID()}`;
    expect((await ownerSends(name, { text: `The owner ${secret}` })).status).toBe(201);
    const before = await stored(name);
    /**
     * The chat's post, from wherever the tab is now. As JSON it's what the chat sends, and
     * from another site a browser asks the hub's leave first. As plain text a browser sends
     * it unasked, from anywhere, without reading the answer.
     */
    const post = (message: Sent, as: "json" | "text") =>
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
        [`${hubURL}/p/${name}/messages`, JSON.stringify({ id, ...message }), as] as const,
      );
    /** The chat's look at the conversation, from wherever the tab is now. */
    const read = () =>
      page.evaluate(async (url) => {
        try {
          const res = await fetch(url, { credentials: "include" });
          return `answered ${res.status}: ${await res.text()}`;
        } catch (err) {
          return `threw ${(err as Error).name}`;
        }
      }, `${hubURL}/p/${name}/messages?id=${id}`);

    await page.goto(`${attackerURL}/control`);
    const said: string[] = [];
    for (const as of ["text", "json"] as const) {
      said.push(await post({ key: `typed-${as}`, text: "From another site" }, as));
      said.push(await post({ key: `pressed-${as}`, action: "acknowledge", item: "INC-2041" }, as));
    }
    said.push(await read());
    test
      .info()
      .annotations.push({ type: "the other site's requests", description: said.join("; ") });
    expect(said.join("; ")).not.toContain(secret);
    expect(await stored(name)).toEqual(before);
    expect(await collect(name, { action: "acknowledge" })).toEqual([]);

    // The control: the same requests from the hub's own page are the owner's.
    await page.goto(`/p/${name}`);
    expect(await post({ key: "typed-here", text: "From the hub's page" }, "json")).toBe(
      "sent, answered 201",
    );
    expect(await read()).toContain(`The owner ${secret}`);
    expect(await stored(name)).toEqual([...before, "you: From the hub's page"]);
  });

  test("the home screen says how many of a page's messages wait for an answer", async ({
    page,
  }) => {
    const title = `Waiting ${randomUUID().slice(0, 8)}`;
    const name = await answersPage({ title });
    const card = page.getByRole("link", { name: new RegExp(title) });
    await page.goto("/");
    await expect(card).toBeVisible();
    await expect(card).not.toContainText("for an answer");

    await page.goto(`/p/${name}`);
    await openChat(page);
    await say(page, "Which incident is oldest?");
    await page.goto("/");
    await expect(card).toContainText("1 message waits for an answer");

    // A button's answer waits like a typed message.
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2041" })).status).toBe(201);
    await page.reload();
    await expect(card).toContainText("2 messages wait for an answer");

    // One an agent holds is still waiting; one it answered isn't.
    const [typed] = await collect(name);
    await page.reload();
    await expect(card).toContainText("2 messages wait for an answer");
    expect((await reply(typed.id, "INC-2038.")).status).toBe(201);
    await page.reload();
    await expect(card).toContainText("1 message waits for an answer");
    const [pressed] = await collect(name, { action: "acknowledge" });
    expect((await reply(pressed.id, "Acknowledged.")).status).toBe(201);
    await page.reload();
    await expect(card).toBeVisible();
    await expect(card).not.toContainText("for an answer");
  });

  test("on a wide screen the facts come first, then Ask, and Delete last, in the order Tab meets them", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const name = await answersPage();
    const pushed = await pushData(name, {
      data: incidents,
      data_as_of: new Date().toISOString(),
      change_note: "Two incidents are open after the night's run.",
    });
    expect(pushed.status).toBe(200);
    await page.goto(`/p/${name}`);
    await expect(askButton(page)).toBeVisible();
    // The agent's note is a fact: before the keys, and before them for Tab too.
    const note = page.getByTitle("Show the whole note");
    await expect(note).toBeVisible();
    expect((await note.boundingBox())?.x ?? 0).toBeLessThan(
      (await askButton(page).boundingBox())?.x ?? 0,
    );
    // Tab follows the document's order, and there the note comes before Ask too. The bar
    // is drawn again when the hub's first event arrives, and a note caught as it's being
    // replaced is in no document at all: so this looks until it holds.
    await expect
      .poll(() =>
        note.evaluate((n) => {
          const ask = document.getElementById("ask");
          return (
            ask !== null &&
            (n.compareDocumentPosition(ask) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
          );
        }),
      )
      .toBe(true);
    const left = async (label: string) =>
      (await page.getByRole("button", { name: label, exact: true }).boundingBox())?.x ?? -1;
    const xs = [
      await left((await askButton(page).textContent()) ?? ""),
      await left("Share"),
      await left("Delete"),
    ];
    expect(xs.every((x) => x > 0)).toBe(true);
    expect([...xs].sort((a, b) => a - b)).toEqual(xs);
    // The keys stay on one row, though the facts before them take most of it.
    const tops = new Set<number>();
    for (const key of [
      askButton(page),
      page.getByRole("button", { name: "Delete", exact: true }),
    ]) {
      tops.add(Math.round((await key.boundingBox())?.y ?? -1));
    }
    expect(tops.size).toBe(1);
    // They're keys you can see and press, not small links.
    for (const label of ["Download data", "Share", "Delete"]) {
      const box = await page.getByRole("button", { name: label, exact: true }).boundingBox();
      expect(box?.height, label).toBeGreaterThanOrEqual(40);
    }
    expect((await askButton(page).boundingBox())?.height).toBeGreaterThanOrEqual(40);
    // Narrowed to a phone's width, the note goes under "More".
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(note).toBeHidden();
    await page.getByRole("button", { name: "More", exact: true }).click();
    await expect(note).toBeVisible();
  });

  test("on a phone an agent's long name wraps inside Ask, and More opens the rest under it", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const agent = "the-nightly-incident-triage-agent-for-payments-and-checkout";
    const name = await answersPage({ agent });
    await page.goto(`/p/${name}`);
    const ask = askButton(page, agent);
    await expect(ask).toBeVisible();
    const fits = async () => {
      const box = await ask.boundingBox();
      return (box?.x ?? -1) >= 0 && (box?.x ?? 0) + (box?.width ?? 0) <= 390;
    };
    expect(await fits()).toBe(true);
    // The name wrapped onto more than one line, all of it inside the key.
    const label = await ask.evaluate((key) => {
      const text = document.createRange();
      text.selectNodeContents(key);
      const lines = new Set([...text.getClientRects()].map((r) => Math.round(r.top))).size;
      const [t, k] = [text.getBoundingClientRect(), key.getBoundingClientRect()];
      const inside =
        t.top >= k.top && t.bottom <= k.bottom && t.left >= k.left && t.right <= k.right;
      return { lines, inside };
    });
    expect(label.lines).toBeGreaterThan(1);
    expect(label.inside).toBe(true);
    const more = page.getByRole("button", { name: "More", exact: true });
    await expect(page.getByRole("button", { name: "Share", exact: true })).toBeHidden();
    await more.click();
    await expect(page.getByRole("button", { name: "Less", exact: true })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await expect(page.getByRole("button", { name: "Share", exact: true })).toBeVisible();
    expect(await fits()).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  });

  test("on a phone the chat opens under the page: a message goes and its reply comes", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const frame = page.locator("iframe");
    await expect(incidentButton(page, "Checkout errors")).toBeVisible();
    const alone = await frame.boundingBox();
    // The button is in the bar itself, not under "More".
    await expect(askButton(page)).toBeVisible();
    await expect(page.getByRole("button", { name: "More" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    const panel = await openChat(page);
    const [chat, held] = [await panel.boundingBox(), await frame.boundingBox()];
    // Under the page and as wide as the screen; the page keeps a part of it.
    expect(chat?.width).toBe(390);
    expect(chat?.y).toBeGreaterThanOrEqual((held?.y ?? 0) + (held?.height ?? 0));
    expect((chat?.y ?? 0) + (chat?.height ?? 0)).toBeLessThanOrEqual(844);
    expect(held?.height).toBeGreaterThan(150);
    await expect(incidentButton(page, "Checkout errors")).toBeInViewport();
    // Nothing spills past the screen.
    expect(
      await page.evaluate(() => [
        document.documentElement.scrollWidth,
        document.documentElement.scrollHeight,
      ]),
    ).toEqual([390, 844]);

    await say(page, "Which incident is oldest?");
    const [question] = await collect(name, { wait: 5 });
    expect((await reply(question.id, "INC-2038, open since Friday.")).status).toBe(201);
    await expect(panel.getByText("INC-2038, open since Friday.")).toBeInViewport();
    await expect(chatBox(page)).toBeInViewport();
    await expect(panel.getByRole("button", { name: "Send" })).toBeInViewport();

    // Closed, the page has the screen again.
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(panel).toBeHidden();
    await expect(askButton(page)).toBeFocused();
    expect((await frame.boundingBox())?.height).toBe(alone?.height);
  });

  test("two tabs of the same page each show the conversation once, whichever tab sent what", async ({
    page,
    context,
  }) => {
    const name = await answersPage();
    const other = await context.newPage();
    for (const tab of [page, other]) {
      await tab.goto(`/p/${name}`);
      await chatOpened(tab);
    }
    await say(page, "From the first tab");
    await expect
      .poll(() => shown(other), { timeout: 10_000 })
      .toEqual([{ from: "you", says: "From the first tab" }]);
    await say(other, "From the second tab");
    const [, second] = await collect(name);
    expect((await reply(second.id, "To the second tab")).status).toBe(201);

    // A button pressed in the first tab.
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);

    const whole = [
      { from: "you", says: "From the first tab" },
      { from: "you", says: "From the second tab" },
      { from: "agent", says: "To the second tab" },
      { from: "you", says: "acknowledge · INC-2041" },
    ];
    for (const tab of [page, other]) {
      await expect.poll(() => shown(tab), { timeout: 10_000 }).toEqual(whole);
    }
    // And once more round, each tab still has it once.
    await page.waitForTimeout(3500);
    for (const tab of [page, other]) expect(await shown(tab)).toEqual(whole);
    expect(await stored(name)).toEqual([
      "you: From the first tab",
      "you: From the second tab",
      "agent: To the second tab",
      "you: acknowledge INC-2041",
    ]);
  });

  test("back, forward and a reload bring the conversation back once, and send nothing again", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto("/");
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    await say(page, "Before going back");
    const [question] = await collect(name);
    expect((await reply(question.id, "An answer")).status).toBe(201);
    await expect(panel.getByText("An answer")).toBeVisible();
    const sent = posts(page, name);
    const whole = [
      { from: "you", says: "Before going back" },
      { from: "agent", says: "An answer" },
    ];

    await page.goBack();
    await expect(page).toHaveURL(`${hubURL}/`);
    await page.goForward();
    await expect(page).toHaveURL(`${hubURL}/p/${name}`);
    await chatOpened(page);
    await expect.poll(() => shown(page)).toEqual(whole);

    await page.reload();
    await chatOpened(page);
    await expect.poll(() => shown(page)).toEqual(whole);
    await expect(chatBox(page)).toHaveValue("");
    expect(sent).toEqual([]);
    expect(await stored(name)).toEqual(["you: Before going back", "agent: An answer"]);
  });

  test("a reload while a send is on its way: the message the hub took shows once afterwards", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    await openChat(page);
    let took: () => void = () => {};
    const taken = new Promise<void>((resolve) => {
      took = resolve;
    });
    // The hub takes the message; the tab is loaded again before its answer arrives.
    await page.route(messagesOf(name), async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      await route.fetch();
      took();
    });
    await chatBox(page).fill("Sent just before a reload");
    await chatBox(page).press("Enter");
    await taken;
    await page.reload();
    await page.unrouteAll({ behavior: "ignoreErrors" });

    await chatOpened(page);
    await expect
      .poll(() => shown(page))
      .toEqual([{ from: "you", says: "Sent just before a reload" }]);
    await expect(chatBox(page)).toHaveValue("");
    await page.waitForTimeout(3500);
    expect(await shown(page)).toEqual([{ from: "you", says: "Sent just before a reload" }]);
    expect(await stored(name)).toEqual(["you: Sent just before a reload"]);
  });
});

// The agent's side, as its code calls it. No browser is needed for it.
test.describe("an agent's code", () => {
  test("a collected message is its collector's alone, typed messages and a button's answers are asked for apart, and each takes one reply", async () => {
    const name = await answersPage();
    for (const text of ["First question", "Second question"]) {
      expect((await ownerSends(name, { text })).status).toBe(201);
    }
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2041" })).status).toBe(201);

    // Asking any other way reserves nothing: a GET or a HEAD may be sent twice by anything
    // on the way, so for those the address isn't there at all. The first message is still
    // there for the collect below.
    for (const method of ["GET", "HEAD"]) {
      const res = await fetch(`${hubURL}/api/v1/pages/${name}/messages/collect`, {
        method,
        headers: { Authorization: `Bearer ${process.env.HITOKOMA_E2E_KEY}` },
      });
      expect(res.status, method).toBe(404);
      expect(await res.text(), method).not.toContain("First question");
    }
    expect(await conversation(name)).toMatchObject({ waiting: 3, answering: false });

    // One at a time: the first is held, and doesn't keep back the one after it.
    const [first] = await collect(name, { limit: 1 });
    expect(first).toMatchObject({ text: "First question", history: [] });
    const [second, ...more] = await collect(name);
    expect(second.text).toBe("Second question");
    expect(second.history.map((h) => `${h.from}: ${h.text}`)).toEqual(["owner: First question"]);
    expect(more).toEqual([]);
    // Both are held now: another collector gets nothing, even if it waits a moment.
    const started = Date.now();
    expect(await collect(name, { wait: 1 })).toEqual([]);
    expect(Date.now() - started).toBeGreaterThanOrEqual(900);

    // The button's answers come only when asked for by its action, and with no history: a
    // button's handler has no use for what the owner wrote.
    expect(await collect(name, { action: "escalate" })).toEqual([]);
    const [pressed, ...others] = await collect(name, { action: "acknowledge" });
    expect(pressed).toMatchObject({
      page: name,
      text: "acknowledge INC-2041",
      action: "acknowledge",
      item: "INC-2041",
      history: [],
    });
    expect(others).toEqual([]);

    // One reply each. The same reply again, by its key, is the same reply; another isn't
    // taken.
    const replied = await reply(first.id, "The first answer", "reply-1");
    expect(replied.status).toBe(201);
    expect(replied.body).toEqual({ id: expect.any(Number), reply_to: first.id, page: name });
    const again = await reply(first.id, "The first answer", "reply-1");
    expect(again.status).toBe(200);
    expect(again.body).toEqual(replied.body);
    for (const key of [undefined, "reply-2"]) {
      const other = await reply(first.id, "Another answer altogether", key);
      expect(other.status).toBe(409);
      expect(other.body.error).toContain("already answered");
    }
    for (const id of [999_999_999, "abc", 0]) {
      expect((await reply(id, "To nobody")).status, String(id)).toBe(404);
    }
    // A reply isn't a message of the owner's: it can't be replied to.
    expect((await reply(replied.body.id ?? 0, "To a reply")).status).toBe(404);
    expect((await reply(second.id, "  ")).status).toBe(400);

    expect(await stored(name)).toEqual([
      "you: First question",
      "you: Second question",
      "you: acknowledge INC-2041",
      "agent: The first answer",
    ]);
    expect(await conversation(name)).toMatchObject({ waiting: 2, answering: true });

    // What the hub refuses.
    expect((await collecting(`${name}-none`)).status).toBe(404);
    expect((await collecting(name, { action: "Not a name" })).status).toBe(400);
    expect((await collecting(name, { wait: -1 })).status).toBe(400);
    const keyless = await fetch(`${hubURL}/api/v1/pages/${name}/messages/collect`, {
      method: "POST",
    });
    expect(keyless.status).toBe(401);
  });

  test("an agent that waits is woken by the owner's next message, and by nothing else", async () => {
    const name = await answersPage();
    const other = await answersPage();
    const started = Date.now();
    const waiting = collect(name, { wait: 30 });
    const pressed = collect(name, { action: "acknowledge", wait: 30 });
    // A message for another page, and data for this one: neither is what it waits for.
    expect((await ownerSends(other, { text: "For another page" })).status).toBe(201);
    await send(name, incidents);
    const early = await Promise.race([
      waiting,
      new Promise<string>((resolve) => setTimeout(() => resolve("still waiting"), 1500)),
    ]);
    expect(early).toBe("still waiting");

    expect((await ownerSends(name, { text: "For this page" })).status).toBe(201);
    expect((await waiting).map((m) => m.text)).toEqual(["For this page"]);
    expect(Date.now() - started).toBeLessThan(10_000);
    // The one waiting for the button's answers got none of that: it wakes for its own.
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2038" })).status).toBe(201);
    expect((await pressed).map((m) => m.item)).toEqual(["INC-2038"]);
    expect(Date.now() - started).toBeLessThan(10_000);
    expect((await collect(other)).map((m) => m.text)).toEqual(["For another page"]);

    // A page deleted under an agent that waits for it ends the wait: the page is gone. So
    // does one deleted and made again: the wait was for the page that had the name then,
    // and what's written to the new one stays with the new one.
    const gone = collecting(name, { wait: 30 });
    const remade = collecting(other, { wait: 30 });
    await new Promise((resolve) => setTimeout(resolve, 300));
    const deleted = Date.now();
    await deletePage(name, await pageId(name));
    await deletePage(other, await pageId(other));
    await answersPage({ name: other });
    expect((await ownerSends(other, { text: "For the new page" })).status).toBe(201);
    expect((await gone).status).toBe(404);
    expect((await remade).status).toBe(404);
    expect(Date.now() - deleted).toBeLessThan(10_000);
    expect(await stored(other)).toEqual(["you: For the new page"]);
    expect((await collect(other)).map((m) => m.text)).toEqual(["For the new page"]);
  });
});

test.describe("a page's answer buttons", () => {
  test("a button's answer, end to end: the hub asks in its own words, sends on Send, and the reply comes to the chat", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const stillTheTab = await mark(page);
    const sent = posts(page, name);
    const button = incidentButton(page, "Checkout errors");
    await expect(button).toHaveText("Acknowledge INC-2041");
    await button.click();

    // The hub's own dialog: what will be sent, as the hub would say it.
    const dialog = sendDialog(page);
    await expect(dialog.getByRole("term")).toHaveText(["Answer", "About"]);
    await expect(dialog.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);
    await expect(dialog).toContainText(
      "e2e gets exactly this, and its reply comes to the chat. The button's wording is the page's own.",
    );
    await expect(dialog).not.toContainText("Checkout errors");
    await expect(dialog.getByRole("button")).toHaveText(["Cancel", "Send"]);
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    // Nothing has gone anywhere yet.
    await page.waitForTimeout(500);
    expect(sent).toEqual([]);
    expect(await stored(name)).toEqual([]);

    await dialog.getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    // The other button is as it was.
    await expect(incidentButton(page, "Email delays")).toBeEnabled();
    expect(sent).toEqual([
      { id: await pageId(name), key: sent[0].key, action: "acknowledge", item: "INC-2041" },
    ]);

    // The agent asks for the button's answers by its action. They aren't among the
    // messages the owner typed.
    expect(await collect(name)).toEqual([]);
    const [pressed, ...more] = await collect(name, { action: "acknowledge" });
    expect(more).toEqual([]);
    expect(pressed).toMatchObject({
      page: name,
      text: "acknowledge INC-2041",
      action: "acknowledge",
      item: "INC-2041",
      history: [],
    });

    // The owner writes meanwhile, so the reply to come won't be right under its answer.
    const panel = await openChat(page);
    await say(page, "And who is on call?");
    // The agent acts on it: the page's data says so, and then its reply does.
    await send(name, {
      incidents: [{ ...incidents.incidents[0], acknowledged: true }, incidents.incidents[1]],
    });
    expect((await reply(pressed.id, "Acknowledged INC-2041; the page shows it.")).status).toBe(201);
    await expect(page.frameLocator("iframe").getByText("INC-2041 is acknowledged")).toBeVisible();
    await expect(panel.getByText("Acknowledged INC-2041; the page shows it.")).toBeVisible();
    // The answer reads as the hub's dialog had it, and the reply says which it answers.
    expect(await shown(page)).toEqual([
      { from: "you", says: "acknowledge · INC-2041" },
      { from: "you", says: "And who is on call?" },
      {
        from: "agent",
        says: "Acknowledged INC-2041; the page shows it.",
        quotes: "acknowledge · INC-2041",
      },
    ]);
    expect(await stillTheTab()).toBe(true);
  });

  test("the dialog never shows the button's label, and an answer about nothing has no item", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    // The button that isn't about an incident: the last on the page.
    const button = page.frameLocator("iframe").locator("main > button");
    await expect(button).toHaveText("Cancel my subscription");
    await button.click();
    const dialog = sendDialog(page);
    await expect(dialog.getByRole("term")).toHaveText(["Answer"]);
    await expect(dialog.getByRole("definition")).toHaveText(["escalate"]);
    await expect(dialog).not.toContainText("subscription");
    await dialog.getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);

    const [pressed] = await collect(name, { action: "escalate" });
    expect(pressed).toMatchObject({ text: "escalate", action: "escalate", history: [] });
    expect(pressed.item).toBeUndefined();
    await openChat(page);
    await expect.poll(() => shown(page)).toEqual([{ from: "you", says: "escalate" }]);
  });

  test("Send pressed twice sends one answer", async ({ page }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const sent = posts(page, name);
    const { held, release } = await holdPosts(page, name);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    const dialog = sendDialog(page);
    const press = dialog.getByRole("button", { name: "Send" });
    await press.dblclick();
    await held;
    // While it's on its way neither key can be pressed, however hard.
    await expect(press).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeDisabled();
    await press.click({ force: true });
    await press.focus();
    await page.keyboard.press("Enter");
    await page.waitForTimeout(300);
    release();
    await answerSent(page, button);
    expect(sent).toHaveLength(1);
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);
  });

  test("an answer whose send failed is sent again as itself: the hub has it once", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const sent = posts(page, name);
    await nextPost(page, name, answerLost);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    const dialog = sendDialog(page);
    await dialog.getByRole("button", { name: "Send" }).click();

    // The owner is told, in the dialog, and can try again or give up. The button on the
    // page doesn't say it went.
    await expect(dialog.getByRole("alert")).toHaveText("Can't reach the hub. Try again.");
    await expect(dialog.getByRole("button")).toHaveText(["Cancel", "Send"]);
    await expect(dialog.getByRole("button", { name: "Send" })).toBeEnabled();
    await expect(button).toHaveText("Acknowledge INC-2041");
    // The hub took it, though the tab can't know.
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);

    await dialog.getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    expect(sent).toHaveLength(2);
    expect(sent[1]).toEqual(sent[0]);
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);
    expect(await collect(name, { action: "acknowledge" })).toHaveLength(1);
  });

  test("Escape before Send is a Cancel; Escape while the answer is on its way doesn't close the dialog", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const { held, release } = await holdPosts(page, name);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    const dialog = sendDialog(page);
    await dialog.getByRole("button", { name: "Send" }).click();
    await held;
    // The owner would be left not knowing whether it went.
    await page.keyboard.press("Escape");
    await page.waitForTimeout(300);
    await expect(dialog).toBeVisible();
    release();
    await answerSent(page, button);
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);

    // On another page, Escape while the dialog still asks: nothing is sent.
    const other = await answersPage();
    await page.goto(`/p/${other}`);
    await incidentButton(page, "Checkout errors").click();
    await expect(sendDialog(page).getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.waitForTimeout(WAIT_MS);
    await expect(incidentButton(page, "Checkout errors")).toHaveText("Acknowledge INC-2041");
    expect(await stored(other)).toEqual([]);
  });

  // A browser lets a page hold Escape back only so often: pressed again and again, it
  // closes the dialog whatever the page says. The owner must still learn how the send went.
  test("Escape pressed again and again while the answer is on its way: the owner is still told when it fails", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    let fail: () => void = () => {};
    const failing = new Promise<void>((resolve) => {
      fail = resolve;
    });
    await nextPost(page, name, async (route) => {
      await failing;
      await route.abort();
    });
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    for (let i = 0; i < 4; i++) {
      await page.keyboard.press("Escape");
      await page.waitForTimeout(100);
    }
    fail();
    // Nothing was sent. Somewhere on the hub's page the owner reads that it didn't go.
    await expect(page.getByRole("alert")).toContainText("Can't reach the hub");
    await expect(button).toHaveText("Acknowledge INC-2041");
    expect(await stored(name)).toEqual([]);
  });

  test("after Cancel the page's buttons stay quiet for ten seconds, then ask again", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    // Read after the dialog went, so the page's own ten seconds began a little before.
    const cancelled = Date.now();
    await expect(button).toHaveText("Acknowledge INC-2041");

    // At once, and eight seconds on, a press shows nothing: of this button or the other.
    await button.click();
    await page.waitForTimeout(WAIT_MS);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.waitForTimeout(8000 - (Date.now() - cancelled));
    await incidentButton(page, "Email delays").click();
    // Past ten, neither press has come up by itself: they were dropped, not kept.
    await page.waitForTimeout(10_500 - (Date.now() - cancelled));
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(await stored(name)).toEqual([]);

    // And the buttons ask again.
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);
  });

  test("a second request while the dialog is open shows nothing, and Send sends what the dialog said", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    const dialog = sendDialog(page);
    await expect(dialog.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);
    // The page asks about the other incident while the owner decides about the first.
    await pageAsks(page, "ui/answer", { action: "acknowledge", item: "INC-2038" });
    await page.waitForTimeout(WAIT_MS);
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await expect(dialog.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();

    await dialog.getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    // The request it ignored doesn't come up afterwards, and its button says nothing went.
    await page.waitForTimeout(WAIT_MS);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(incidentButton(page, "Email delays")).toHaveText("Acknowledge INC-2038");
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);
  });

  // The dialog takes the focus from the chat's box. Enter, meant for the chat, lands on
  // Cancel: it sends neither the answer nor the half-typed message.
  test("a dialog that opens while the owner types in the chat takes Enter as Cancel, and the draft stays", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    await openChat(page);
    const sent = posts(page, name);
    await chatBox(page).pressSequentially("Half a thou");
    await pageAsks(page, "ui/answer", { action: "acknowledge", item: "INC-2041" });
    await expect(sendDialog(page).getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.type("ght");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.waitForTimeout(WAIT_MS);
    expect(sent).toEqual([]);
    expect(await stored(name)).toEqual([]);
    await expect(chatBox(page)).toHaveValue("Half a thou");
  });

  test("on the sample a button only shows what it would ask: no Send, and the hub takes no answer for the page", async ({
    page,
  }) => {
    const name = await answersPage({ data: null });
    await page.goto(`/p/${name}`);
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    const sent = posts(page, name);
    const button = incidentButton(page, "Checkout errors");
    await button.click();

    const preview = page.getByRole("dialog", { name: "Nothing is sent from the sample" });
    await expect(preview).toContainText(
      "This page shows its sample. Once e2e has sent data, this button asks you to send:",
    );
    await expect(preview.getByRole("term")).toHaveText(["Answer", "About"]);
    await expect(preview.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);
    await expect(preview.getByRole("button")).toHaveText(["Close"]);
    await preview.getByRole("button", { name: "Close" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    // Closing it wasn't saying no: the next press shows it again, after the moment's pause.
    await button.click();
    await expect(preview).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(button).toHaveText("Acknowledge INC-2041");
    expect(sent).toEqual([]);

    // The hub itself refuses a button's answer for a page with no data, whoever sends it:
    // here the owner's own browser, with the request the dialog would have made.
    const direct = await ownerSends(name, { action: "acknowledge", item: "INC-2041" });
    expect(direct.status).toBe(400);
    expect(direct.body.error).toBe(
      "this page shows its sample: its buttons send nothing until the agent has sent data",
    );
    expect(await stored(name)).toEqual([]);
    expect(await collect(name, { action: "acknowledge" })).toEqual([]);

    // The control: what the owner types is theirs to send, sample or not, and once the
    // agent has sent data the same request is taken.
    expect((await ownerSends(name, { text: "When does the data come?" })).status).toBe(201);
    await send(name, incidents);
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2041" })).status).toBe(201);
    expect(await stored(name)).toEqual([
      "you: When does the data come?",
      "you: acknowledge INC-2041",
    ]);
  });

  // The hub's page checks an answer against the data it handed the frame, and the hub
  // checks again when the answer arrives, against the data the page has then.
  test("an answer about something the agent's data no longer has isn't sent, and the dialog says why", async ({
    page,
  }) => {
    const name = await answersPage();
    await page.goto(`/p/${name}`);
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    const dialog = sendDialog(page);
    await expect(dialog).toBeVisible();

    // The agent's next run arrives while the owner decides: the incident is closed.
    await send(name, { incidents: [incidents.incidents[1]] });
    await expect(page.frameLocator("iframe").getByText("answers page: 1 open")).toBeVisible();
    await dialog.getByRole("button", { name: "Send" }).click();
    await expect(dialog.getByRole("alert")).toHaveText(
      `"INC-2041" isn't in the page's data any more: the page has changed since`,
    );
    expect(await stored(name)).toEqual([]);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);

    // Asked for by the page itself, it never gets a Send: the owner is told why instead.
    // (The tab is loaded again first: after that Cancel it would be quiet for ten seconds.)
    await page.reload();
    await expect(page.frameLocator("iframe").getByText("answers page: 1 open")).toBeVisible();
    await pageAsks(page, "ui/answer", { action: "acknowledge", item: "INC-2041" });
    const refusal = page.getByRole("dialog", { name: "This answer can't be sent" });
    await expect(refusal).toContainText(
      "An answer can only be about a value in the page's data, such as an incident's id.",
    );
    await expect(refusal.getByRole("button")).toHaveText(["Close"]);
    // And the hub refuses it from the owner's own browser.
    const direct = await ownerSends(name, { action: "acknowledge", item: "INC-2041" });
    expect(direct.status).toBe(400);
    expect(await stored(name)).toEqual([]);
    // The control: the incident the data still has is taken.
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2038" })).status).toBe(201);
  });

  test("an answer dialog opened for a page since deleted and made again sends nothing to the new page", async ({
    page,
  }) => {
    const name = await answersPage({ title: "The first page" });
    await page.goto(`/p/${name}`);
    await incidentButton(page, "Checkout errors").click();
    const dialog = sendDialog(page);
    await expect(dialog.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);

    // The new page has the same incidents in its data: only its hidden id tells them apart.
    await remadeUnder(page, name, "Another page", async () => {
      const answer = page.waitForResponse((r) => isChat(name, "POST")(r.request()));
      await dialog.getByRole("button", { name: "Send" }).click();
      expect((await answer).status()).toBe(400);
      // Marked: the dialog is still up here only because the tab hasn't seen the change.
      await expect(dialog.getByRole("alert")).toContainText(
        "this isn't the page you were looking at",
      );
    });
    expect(await stored(name)).toEqual([]);
    expect(await collect(name, { action: "acknowledge" })).toEqual([]);
    // The control: asked on the new page, the same answer is the new page's.
    expect((await ownerSends(name, { action: "acknowledge", item: "INC-2041" })).status).toBe(201);
    expect(await stored(name)).toEqual(["you: acknowledge INC-2041"]);
  });
});

test.describe("a visitor with a share link", () => {
  test("has no chat: no button, no panel, buttons that can't be pressed, and nothing from the chat's addresses", async ({
    page,
    visitor,
  }) => {
    const name = await answersPage();
    const secret = `said-${randomUUID()}`;
    expect((await ownerSends(name, { text: `The owner ${secret}` })).status).toBe(201);
    const [question] = await collect(name);
    expect((await reply(question.id, `The agent ${secret}`)).status).toBe(201);
    const link = await share(name);
    await openLink(visitor, link);
    await expect(incidentButton(visitor, "Checkout errors")).toBeVisible();

    // Nothing to open a chat with, and no chat.
    await expect(visitor.getByRole("button", { name: /Ask/ })).toHaveCount(0);
    await expect(visitor.getByRole("complementary")).toHaveCount(0);
    await expect(visitor.getByRole("textbox")).toHaveCount(0);
    await expect(visitor.locator("#chat, #ask")).toHaveCount(0);
    expect(await visitor.content()).not.toContain(secret);
    // Every answer button is there to be seen, and can't be pressed.
    const buttons = visitor.frameLocator("iframe").getByRole("button");
    await expect(buttons).toHaveText([
      "Acknowledge INC-2041",
      "Acknowledge INC-2038",
      "Cancel my subscription",
    ]);
    for (const button of await buttons.all()) {
      await expect(button).toBeDisabled();
      await expect(button).toHaveAttribute("title", "Only this page's owner can answer");
    }

    // The chat's own requests, made from the visitor's tab as any script there could.
    const ask = (tab: Page, path: string, post?: unknown) =>
      tab.evaluate(
        async ([path, post]) => {
          const res = await fetch(path, {
            method: post === undefined ? "GET" : "POST",
            headers: post === undefined ? {} : { "Content-Type": "application/json" },
            body: post === undefined ? undefined : JSON.stringify(post),
          });
          return { status: res.status, body: await res.text() };
        },
        [path, post] as const,
      );
    const typed = { id: link.id, key: "from-a-visitor", text: "From a visitor" };
    const pressed = {
      id: link.id,
      key: "pressed-by-a-visitor",
      action: "acknowledge",
      item: "INC-2041",
    };
    const refused = {
      "the conversation": await ask(visitor, `/p/${name}/messages?id=${link.id}`),
      "a typed message": await ask(visitor, `/p/${name}/messages`, typed),
      "a button's answer": await ask(visitor, `/p/${name}/messages`, pressed),
    };
    for (const [what, answer] of Object.entries(refused)) {
      expect(answer.status, what).toBe(401);
      expect(answer.body, what).not.toContain(secret);
    }
    // Their own addresses have no such thing.
    for (const path of [`/shared/${name}/messages?id=${link.id}`, `/s/${name}/messages`]) {
      const answer = await ask(visitor, path);
      expect(answer.status, path).toBe(404);
      expect(answer.body, path).not.toContain(secret);
    }
    expect((await ask(visitor, `/shared/${name}/messages`, typed)).status).not.toBe(201);
    // The agents' addresses want the hub's key, which a link isn't.
    expect((await ask(visitor, `/api/v1/pages/${name}/messages/collect`, {})).status).toBe(401);
    expect(
      (await ask(visitor, `/api/v1/messages/${question.id}/reply`, { text: "x" })).status,
    ).toBe(401);
    // What a visitor is handed with the page says nothing of messages.
    const data = await ask(visitor, `/shared/${name}/data`);
    expect(data.status).toBe(200);
    expect(data.body).not.toContain(secret);
    expect(Object.keys(JSON.parse(data.body)).sort()).toEqual(
      ["delivery", "freshness", "data_rev", "layout_rev", "page_id", "sample", "title"].sort(),
    );

    // A request from the page itself, as its button would make if it could be pressed, and
    // one the owner would be told can't be sent: a visitor is shown nothing for either.
    await pageAsks(visitor, "ui/answer", { action: "acknowledge", item: "INC-2041" });
    await pageAsks(visitor, "ui/answer", { action: "acknowledge", item: "INC-9999" });
    await visitor.waitForTimeout(WAIT_MS);
    await expect(visitor.getByRole("dialog")).toHaveCount(0);
    expect(await stored(name)).toEqual([`you: The owner ${secret}`, `agent: The agent ${secret}`]);

    // The control: the same questions and the same request, in the owner's tab.
    await page.goto(`/p/${name}`);
    await expect(askButton(page)).toBeVisible();
    await expect(incidentButton(page, "Checkout errors")).toBeVisible();
    for (const button of await page.frameLocator("iframe").getByRole("button").all()) {
      await expect(button).toBeEnabled();
    }
    expect((await ask(page, `/p/${name}/messages?id=${link.id}`)).body).toContain(secret);
    await pageAsks(page, "ui/answer", { action: "acknowledge", item: "INC-2041" });
    await expect(sendDialog(page)).toBeVisible();
    expect((await ask(page, `/p/${name}/messages`, typed)).status).toBe(201);
  });

  test("an open tab shows no sign while the owner and the agent talk: no request, no event, nothing in the page", async ({
    page,
    visitor,
  }) => {
    const name = await answersPage();
    const link = await share(name);
    await openLink(visitor, link);
    await expect(incidentButton(visitor, "Checkout errors")).toBeVisible();

    // Everything the visitor's tab could notice by: what it asks the hub, what the hub's
    // stream of events tells it (a second listener on the same stream, since the page's
    // own can't be read), what the hub's page hands the sealed frame, and what's on screen.
    const asked: string[] = [];
    visitor.on("request", (r) => asked.push(new URL(r.url()).pathname));
    await visitor.evaluate((events) => {
      const w = window as unknown as Heard;
      w.__events = [];
      const opened = performance.now();
      const stream = new EventSource(events);
      stream.onmessage = () => w.__events.push("message");
      // The hub's "still here", every 25 seconds of nothing to say. One any sooner would
      // be the hub saying something happened.
      stream.addEventListener("tick", () =>
        w.__events.push(performance.now() - opened < 24_000 ? "an early tick" : "tick"),
      );
    }, `/shared/${name}/events`);
    const events = async () =>
      (await visitor.evaluate(() => (window as unknown as Heard).__events)).filter(
        (e) => e !== "tick",
      );
    // A stream says how things stand when it opens, and then only what changes.
    await expect.poll(events).toEqual(["message"]);
    await sealed(visitor).evaluate(() => {
      const w = window as unknown as Heard;
      w.__handed = [];
      window.addEventListener("message", (e) => w.__handed.push(String(e.data?.method)));
    });
    const handed = () => sealed(visitor).evaluate(() => (window as unknown as Heard).__handed);
    const screen = async () => [
      await visitor.locator("body").textContent(),
      await visitor.frameLocator("iframe").locator("body").textContent(),
    ];
    const before = await screen();
    asked.length = 0;

    // The owner and the agent talk, every way they can: typed in the chat with an agent
    // online, answered, and a button's answer sent, held and answered.
    const secret = `said-${randomUUID()}`;
    await page.goto(`/p/${name}`);
    const panel = await openChat(page);
    const waiting = collect(name, { wait: 30 });
    await expect(panel.getByText("Online: an agent is listening", { exact: true })).toBeVisible();
    await say(page, `The owner ${secret}`);
    const [question] = await waiting;
    expect((await reply(question.id, `The agent ${secret}`)).status).toBe(201);
    await expect(panel.getByText(`The agent ${secret}`)).toBeVisible();
    const button = incidentButton(page, "Checkout errors");
    await button.click();
    await sendDialog(page).getByRole("button", { name: "Send" }).click();
    await answerSent(page, button);
    const [pressed] = await collect(name, { action: "acknowledge" });
    expect((await reply(pressed.id, `Acknowledged ${secret}`)).status).toBe(201);
    await expect(panel.getByText(`Acknowledged ${secret}`)).toBeVisible();
    await visitor.waitForTimeout(WAIT_MS);

    expect(asked).toEqual([]);
    expect(await events()).toEqual(["message"]);
    expect(await handed()).toEqual([]);
    expect(await screen()).toEqual(before);
    await expect(visitor.getByRole("dialog")).toHaveCount(0);
    await expect(incidentButton(visitor, "Checkout errors")).toHaveText("Acknowledge INC-2041");
    expect(await visitor.content()).not.toContain(secret);

    // The control: the agent sends data, and each of those watches sees it.
    await send(name, { incidents: [incidents.incidents[1]] });
    await expect(visitor.frameLocator("iframe").getByText("answers page: 1 open")).toBeVisible();
    expect(asked).toContain(`/shared/${name}/data`);
    await expect.poll(events).toEqual(["message", "message"]);
    expect(await handed()).toEqual(["ui/data"]);
    expect(await screen()).not.toEqual(before);
  });
});

type Heard = { __events: string[]; __handed: string[] };

// The Python package and the example agent built on it, run as their users run them,
// against this hub: so the two can't drift apart.
test.describe("the Python package", () => {
  // `make screenshot` names a folder here, and the example's test ends by writing the
  // README's pictures into it, at twice the size so they stay sharp.
  const shots = process.env.HITOKOMA_SHOT;
  if (shots) test.use({ deviceScaleFactor: 2 });

  let scratch: string;
  test.beforeEach(() => {
    needsUV();
    test.slow(); // the first run may set up the package's environment
    scratch = mkdtempSync(join(tmpdir(), "hitokoma-py-"));
  });
  test.afterEach(() => {
    if (scratch) rmSync(scratch, { recursive: true, force: true });
  });

  test("push changes an open page, listen() hears what the owner types, and reply() shows in the chat", async ({
    page,
  }) => {
    const name = await answersPage({ data: null });
    await page.goto(`/p/${name}`);
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    await expect(page.frameLocator("iframe").getByText("answers page: 2 open")).toBeVisible();
    const stillTheTab = await mark(page);
    const panel = await openChat(page);
    await expect(
      panel.getByText("No agent answers questions here yet", { exact: true }),
    ).toBeVisible();

    const script = resolve(import.meta.dirname, "..", "python", "listen.py");
    const running = python(sdk, script, { cwd: scratch, page: name });
    // push(): the open page shows the run's data.
    await expect(page.frameLocator("iframe").getByText("Sent by the Python package")).toBeVisible({
      timeout: 60_000,
    });
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    await expect(page.getByText("“From Python.”")).toBeVisible();
    // listen(): the page's agent is online while it waits.
    await expect(panel.getByText("Online: an agent is listening", { exact: true })).toBeVisible();
    await say(page, "Is anyone there?");
    // reply(): in the chat, once.
    await expect(panel.getByText("The package heard: Is anyone there?")).toBeVisible();
    expect(await stillTheTab()).toBe(true);

    const ran = await running;
    expect(ran.code, ran.err).toBe(0);
    expect(JSON.parse(ran.out)).toEqual({
      sample_before: true,
      data_after: { incidents: [{ id: "INC-7001", title: "Sent by the Python package" }] },
      id: expect.any(Number),
      page: name,
      page_title: "Open incidents",
      text: "Is anyone there?",
      action: null,
      history: [],
    });
    expect(await stored(name)).toEqual([
      "you: Is anyone there?",
      "agent: The package heard: Is anyone there?",
    ]);
    expect(await conversation(name)).toMatchObject({ waiting: 0, answering: false });
  });

  test("the example agent: run.py sends the data and acknowledges what the owner pressed, and answer.py --once answers what they typed", async ({
    page,
  }) => {
    const agent = "incident-tracker";
    const name = `open-incidents-${randomUUID().slice(0, 8)}`;
    const run = async (script: string, ...args: string[]) => {
      const ran = await python(example, resolve(example, script), {
        cwd: scratch,
        page: name,
        args,
      });
      expect(ran.code, `${script}: ${ran.err}`).toBe(0);
      return ran.out;
    };
    // The example writes its own page, as its README says to.
    expect(await run("write_ready_page.py")).toContain(`The page is live: ${hubURL}/p/${name}`);
    await page.goto(`/p/${name}`);
    await expect(page.getByText("Sample data", { exact: true })).toBeVisible();
    const stillTheTab = await mark(page);
    const row = page.frameLocator("iframe").getByRole("row").filter({ hasText: "Checkout errors" });
    await expect(row).toBeVisible();

    // A run: the data arrives in the open page.
    expect(await run("run.py")).toContain("Sent 4 open incidents");
    await expect(page.getByText("Sample data", { exact: true })).toBeHidden();
    // The owner presses Acknowledge on the page, and asks a question in the chat.
    await row.getByRole("button", { name: "Acknowledge INC-2041" }).click();
    const dialog = sendDialog(page, agent);
    await expect(dialog.getByRole("definition")).toHaveText(["acknowledge", "INC-2041"]);
    await dialog.getByRole("button", { name: "Send" }).click();
    await answerSent(page, row.getByRole("button"));
    const panel = await openChat(page, agent);
    await say(page, "Which incident is oldest?", agent);

    // answer.py --once answers what was typed, from its rules, and leaves the button's
    // answer to the code that handles it.
    expect(await run("answer.py", "--once")).toMatch(/^Answered message \d+\.\n$/);
    await expect(
      panel.getByText("INC-2035 (Search lag) has been open longest: 1 day."),
    ).toBeVisible();
    expect(await stored(name)).toEqual([
      "you: acknowledge INC-2041",
      "you: Which incident is oldest?",
      "agent: INC-2035 (Search lag) has been open longest: 1 day.",
    ]);
    // With nothing waiting, it answers nothing and stops.
    expect(await run("answer.py", "--once")).toBe("");

    // The next run records the acknowledgement, sends the data that shows it, and replies.
    expect(await run("run.py")).toMatch(/Sent 4 open incidents[^\n]*\nAnswered message \d+\.\n$/);
    await expect(row.getByText("Acknowledged", { exact: true })).toBeVisible();
    await expect(row.getByRole("button")).toHaveCount(0);
    await expect(panel.getByText("Acknowledged INC-2041; the page shows it.")).toBeVisible();
    await expect
      .poll(() => shown(page))
      .toEqual([
        { from: "you", says: "acknowledge · INC-2041" },
        { from: "you", says: "Which incident is oldest?" },
        { from: "agent", says: "INC-2035 (Search lag) has been open longest: 1 day." },
        {
          from: "agent",
          says: "Acknowledged INC-2041; the page shows it.",
          quotes: "acknowledge · INC-2041",
        },
      ]);
    expect(await stillTheTab()).toBe(true);
    expect((await getPage(name)).body.data).toMatchObject({
      incidents: expect.arrayContaining([
        expect.objectContaining({ id: "INC-2041", acknowledged: true }),
      ]),
    });
    expect(await conversation(name)).toMatchObject({ waiting: 0, answering: false });
    if (shots) await pictures(page, shots);
  });
});
