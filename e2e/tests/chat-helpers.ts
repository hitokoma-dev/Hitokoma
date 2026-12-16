// A page's conversation, for the tests of the owner's chat and of answer buttons. The
// agent's side is in ./api.ts: collect and reply, with the hub's key. Here is the owner's
// side: the chat as a person uses it, and, where a test only needs to know what the hub has
// stored, the requests the chat itself makes, sent with the owner's saved sign-in.
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, type Locator, type Page, type Request } from "@playwright/test";
import { hubURL } from "../hub";
import { createPage } from "./api";
import { asOwner, deletePage, pageId, send } from "./share-helpers";

/** The agent every page of the tests is made by: the chat is named after it. */
export const AGENT = "e2e";

/** What the answers page shows: two open incidents, each with a button about its id. */
export const incidents = {
  incidents: [
    { id: "INC-2041", title: "Checkout errors" },
    { id: "INC-2038", title: "Email delays" },
  ],
};

/**
 * Makes a page from e2e/pages/answers.tsx, as an agent would, and returns its name. Its
 * sample is the two incidents. data is what the agent's first run sends: the same two
 * unless told otherwise, or nothing (null), which leaves the page showing its sample.
 */
export async function answersPage(
  made: { name?: string; title?: string; agent?: string; data?: unknown } = {},
): Promise<string> {
  const source = readFileSync(resolve(import.meta.dirname, "..", "pages", "answers.tsx"), "utf8");
  const name = made.name ?? `answers-${randomUUID().slice(0, 8)}`;
  await createPage({
    name,
    title: made.title ?? "Open incidents",
    agent: made.agent ?? AGENT,
    source,
    sample_data: incidents,
  });
  if (made.data !== null) await send(name, made.data ?? incidents);
  return name;
}

/** A message as the owner's chat is given it. */
export type Line = {
  id: number;
  from: "you" | "agent";
  text: string;
  action?: string;
  item?: string;
  reply_to?: number;
  at: string;
};

/** A page's conversation as the owner's chat fetches it. */
export type Chat = {
  page_id: string;
  answers: "now" | "before" | "never";
  answering: boolean;
  waiting: number;
  messages: Line[];
};

/**
 * The page's conversation as the hub has it, read where the owner's chat reads it. Reading
 * it reserves nothing, so this is how a test says what was stored. id is the page the asker
 * was looking at; left out, it's the page that has the name now. after is the last message
 * the asker has: left out, the conversation is whole.
 */
export async function conversation(
  name: string,
  from: { id?: string; after?: number } = {},
): Promise<Chat> {
  const of = encodeURIComponent(from.id ?? (await pageId(name)));
  const { status, body } = await asOwner(
    "GET",
    `/p/${name}/messages?id=${of}&after=${from.after ?? 0}`,
  );
  expect(status, JSON.stringify(body)).toBe(200);
  return body as unknown as Chat;
}

/** What the hub has stored for the page, a line each: "you: …" or "agent: …". */
export async function stored(name: string): Promise<string[]> {
  return (await conversation(name)).messages.map((m) => `${m.from}: ${m.text}`);
}

/** What the owner's chat posts: typed text, or a button's answer. */
export type Sent = { id?: string; key?: string; text?: string; action?: string; item?: string };

/**
 * Sends a message as the owner's chat does, without the chat: the same request, with the
 * owner's saved sign-in. Left out, id is the page that has the name now, and key is new.
 */
export async function ownerSends(name: string, message: Sent) {
  return asOwner("POST", `/p/${name}/messages`, {
    ...message,
    id: message.id ?? (await pageId(name)),
    key: message.key ?? `t-${randomUUID()}`,
  });
}

/** The button in the page's bar that opens the chat, and counts new replies while it's closed. */
export const askButton = (page: Page, agent = AGENT) =>
  page.getByRole("button", { name: new RegExp(`^Ask ${agent}( · \\d+ new)?$`) });

/** The chat's panel, beside the page. */
export const chatPanel = (page: Page, agent = AGENT) =>
  page.getByRole("complementary", { name: `Messages with ${agent}` });

/** The box the owner types in. */
export const chatBox = (page: Page, agent = AGENT) =>
  page.getByRole("textbox", { name: `Message to ${agent}` });

/** Opens the chat from the bar, and returns its panel. */
export async function openChat(page: Page, agent = AGENT): Promise<Locator> {
  await askButton(page, agent).click();
  await expect(chatPanel(page, agent)).toBeVisible();
  await expect(chatBox(page, agent)).toBeFocused();
  return chatPanel(page, agent);
}

/** Types a message and sends it with Enter. Sent, the box is empty and the message shows. */
export async function say(page: Page, text: string, agent = AGENT) {
  await chatBox(page, agent).fill(text);
  await chatBox(page, agent).press("Enter");
  await expect(chatBox(page, agent)).toHaveValue("");
  // The owner's own line, and the last one with these words: a reply that quotes them, or
  // an earlier message that said the same, is another line.
  await expect(
    chatPanel(page, agent).locator("li.chat-you").filter({ hasText: text }).last(),
  ).toBeVisible();
}

/** A line of the conversation as the chat shows it: who, what, and the question it quotes. */
export type Shown = { from: "you" | "agent"; says: string; quotes?: string };

/** The conversation as the chat shows it now, top to bottom. */
export function shown(page: Page): Promise<Shown[]> {
  return page.evaluate(() =>
    [...document.querySelectorAll("#chat .chat-list > li:not(.chat-empty)")].map((li) => {
      const quote = li.querySelector(".chat-quote");
      return {
        from: li.classList.contains("chat-you") ? ("you" as const) : ("agent" as const),
        says: li.querySelector("p:not(.chat-quote)")?.textContent ?? "",
        ...(quote ? { quotes: quote.textContent ?? "" } : {}),
      };
    }),
  );
}

/** Whether a request is the chat's own to the hub, for the page named name. */
export const isChat = (name: string, method: "GET" | "POST") => (r: Request) =>
  r.method() === method && new URL(r.url()).pathname === `/p/${name}/messages`;

/** Waits for the chat's next look at the hub to be answered. */
export async function nextLook(page: Page, name: string) {
  const res = await page.waitForResponse((r) => isChat(name, "GET")(r.request()));
  await res.finished();
}

/** The sealed frame of the hub's page in this tab. */
export function sealed(page: Page) {
  const frame = page.frames().find((f) => f.url().startsWith(`${hubURL}/frame/`));
  if (!frame) throw new Error("the hub's page has no sealed frame");
  return frame;
}

/**
 * Has the page in the sealed frame send the hub's page a message, as the kit does for a
 * click, but without one: a page's code can ask whenever it likes.
 */
export async function pageAsks(page: Page, method: string, params: unknown) {
  await sealed(page).evaluate(
    ([method, params]) => window.parent.postMessage({ jsonrpc: "2.0", method, params }, "*"),
    [method, params] as const,
  );
}

/**
 * Hides this tab, or shows it again, as far as the hub's page can tell. A browser run by
 * the tests keeps every tab visible, so the page is told what a real one would be.
 */
export async function setHidden(page: Page, hidden: boolean) {
  await page.evaluate((hidden) => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => (hidden ? "hidden" : "visible"),
    });
    document.dispatchEvent(new Event("visibilitychange"));
  }, hidden);
}

/** The hub's own dialog for a button's answer: it asks the owner before anything is sent. */
export const sendDialog = (page: Page, agent = AGENT) =>
  page.getByRole("dialog", { name: `Send this to ${agent}?` });

/**
 * Waits until an answer the owner sent from the hub's dialog has gone: the dialog is
 * closed and, for a page with a real answer button, that button says "Sent" and can't be
 * pressed again. This is the one place that says what "sent" looks like on screen. It
 * doesn't read the dialog's heading, which says "Sent to e2e" for a second today and won't
 * once the dialog closes at once.
 */
export async function answerSent(page: Page, button?: Locator) {
  await expect(page.getByRole("dialog")).toHaveCount(0);
  if (!button) return;
  await expect(button).toHaveText("Sent");
  await expect(button).toBeDisabled();
}

/** Opens the chat unless it's open already, and returns its panel. */
export async function chatOpened(page: Page, agent = AGENT): Promise<Locator> {
  await expect(askButton(page, agent)).toBeVisible();
  if (await chatPanel(page, agent).isHidden()) await askButton(page, agent).click();
  await expect(chatPanel(page, agent)).toBeVisible();
  return chatPanel(page, agent);
}

/**
 * The answers page's button about one incident, found by the incident's title: the button's
 * own wording changes to "Sent" once its answer has gone.
 */
export const incidentButton = (page: Page, title: string) =>
  page.frameLocator("iframe").getByRole("listitem").filter({ hasText: title }).getByRole("button");

/**
 * Leaves this tab open on a page while the page is deleted and another, titled title, is
 * made under its name; returns once the tab shows the new one. meanwhile is what the owner
 * does in the tab before it has seen the change: its requests still name the old page.
 *
 * Today the tab stays as it is, and only the frame and the conversation change under it;
 * it's to load itself again instead. This helper is the one place that waits for the tab
 * to move on, and it waits only for what holds either way: the bar says the new title, and
 * the new page shows in the frame. It promises nothing about an open chat, a dialog or a
 * draft, which the reload will take away.
 */
export async function remadeUnder(
  page: Page,
  name: string,
  title: string,
  meanwhile: () => Promise<void> = async () => {},
) {
  const old = await pageId(name);
  // The tab doesn't see the page gone: when it next looks, another page has the name.
  let release: () => void = () => {};
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  const data = (url: URL) => url.pathname === `/p/${name}/data`;
  await page.route(data, async (route) => {
    await released;
    await route.continue();
  });
  await deletePage(name, old);
  await answersPage({ name, title, data: { incidents: [...incidents.incidents].reverse() } });
  await meanwhile();
  release();
  await expect(page.getByRole("heading", { name: title, level: 1 })).toBeVisible();
  await expect(incidentButton(page, "Checkout errors")).toBeVisible();
  await page.unroute(data);
  expect(await pageId(name)).not.toBe(old);
  return { old };
}
