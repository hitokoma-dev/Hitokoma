// Share links, for the tests that need one without going through the owner's dialog: the
// same requests the dialog makes, sent with the owner's saved sign-in. The dialog itself is
// driven in share.spec.ts.
import { expect, type Page, request } from "@playwright/test";
import { hubURL, ownerState } from "../hub";
import { pushData } from "./api";

/** A browser that never signed in and holds no page's link: no cookies, nothing stored. */
export const nobody = { cookies: [], origins: [] };

/** A page's share link, and its parts. */
export type Link = {
  /** The whole link, as the owner copies it: <hub>/s/<name>#<token>. */
  url: string;
  /** The secret after the #. */
  token: string;
  /** The page's name. */
  name: string;
  /** The page's hidden id, which names its cookie and its frame. */
  id: string;
};

/** How a page's sharing stands, as the hub tells the owner's dialog. */
export type Sharing = {
  status: number;
  body: {
    shared?: boolean;
    url?: string;
    error?: string;
    this_machine_only?: boolean;
    /** Visitors see what the owner did on the page (usePageState). */
    show_state?: boolean;
    /** The link was shared before that was a choice, and has shown it since. */
    shared_before_choice?: boolean;
    /** The sharing as the dialog saw it: a choice names it. */
    share_rev?: number;
  };
};

/** Asks the hub as the owner's browser would, with the sign-in global setup saved. */
export async function asOwner(method: "GET" | "POST", path: string, data?: unknown) {
  const api = await request.newContext({ baseURL: hubURL, storageState: ownerState() });
  try {
    const res = await api.fetch(path, { method, data, headers: { Accept: "application/json" } });
    const text = await res.text();
    let body: unknown;
    try {
      body = JSON.parse(text);
    } catch {
      body = { error: text };
    }
    return { status: res.status(), body: body as Record<string, unknown> };
  } finally {
    await api.dispose();
  }
}

/** The page's hidden id, read where the owner's screen reads it. */
export async function pageId(name: string): Promise<string> {
  const { status, body } = await asOwner("GET", `/p/${name}/data`);
  expect(status, JSON.stringify(body)).toBe(200);
  return String(body.page_id);
}

/** How the page's sharing stands now: what the owner's dialog asks when it opens. */
export async function sharing(name: string): Promise<Sharing> {
  // The hub answers for the page the asker was looking at, named by its hidden id.
  return asOwner("GET", `/p/${name}/share?id=${encodeURIComponent(await pageId(name))}`);
}

/**
 * Presses a key of the owner's Share dialog without the dialog: "on" shares, "new" replaces
 * the link, "off" stops, "show_state" changes what visitors see. id is the page the owner was
 * looking at; left out, it's the page that has the name now. more: the rest of the request,
 * such as show_state and share_rev.
 */
export async function setShare(
  name: string,
  action: "on" | "new" | "off" | "show_state",
  id?: string,
  more: Record<string, unknown> = {},
): Promise<Sharing> {
  return asOwner("POST", `/p/${name}/share`, {
    ...more,
    action,
    id: id ?? (await pageId(name)),
  });
}

/**
 * Ticks or unticks "Show what I've done on the page" as the dialog does: it asks how
 * sharing stands, then names what it saw.
 */
export async function showState(name: string, show: boolean) {
  const now = await sharing(name);
  expect(now.status, JSON.stringify(now.body)).toBe(200);
  const { status, body } = await setShare(name, "show_state", undefined, {
    show_state: show,
    share_rev: now.body.share_rev,
  });
  expect(status, JSON.stringify(body)).toBe(200);
  expect(body.show_state).toBe(show);
}

/** Takes a link apart, and checks it's the page's address with a secret after the #. */
export function linkOf(url: string, name: string, id: string): Link {
  const [address, token = ""] = url.split("#");
  expect(address).toBe(`${hubURL}/s/${name}`);
  expect(token).toMatch(/^[\w-]{40,}$/);
  return { url, token, name, id };
}

/**
 * Shares a page (or, with "new", replaces its link) and returns the link. withState: its
 * visitors see what the owner did on the page, which a new link doesn't unless asked.
 */
export async function share(
  name: string,
  action: "on" | "new" = "on",
  withState = false,
): Promise<Link> {
  const id = await pageId(name);
  const { status, body } = await setShare(name, action, id, { show_state: withState });
  expect(status, JSON.stringify(body)).toBe(200);
  expect(body.shared).toBe(true);
  return linkOf(body.url ?? "", name, id);
}

/** Stops sharing a page. */
export async function stopSharing(name: string) {
  const { status, body } = await setShare(name, "off");
  expect(status, JSON.stringify(body)).toBe(200);
  expect(body.shared).toBe(false);
}

/** Deletes a page as its owner's Delete dialog does: by name and hidden id. */
export async function deletePage(name: string, id: string) {
  const { status, body } = await asOwner("POST", `/p/${name}/delete`, { id });
  expect(status, JSON.stringify(body)).toBe(204);
}

/** Sends a page data, as its agent's run would, so a visitor has something to see. */
export async function send(name: string, data: unknown, asOf = new Date().toISOString()) {
  const res = await pushData(name, { data, data_as_of: asOf });
  expect(res.status, JSON.stringify(res.body)).toBe(200);
}

/** The chip only a shared view has. */
export const sharedChip = (page: Page) =>
  page.getByText("Shared page · your changes aren't kept", { exact: true });

/**
 * Loads an address afresh, as opening it in a new tab does. Asked for the address it's
 * already at, or for one that differs only after the #, a browser loads nothing: it stays
 * in the document it has, and a link's screen has read its token by then.
 */
export async function visit(page: Page, address: string) {
  await page.goto("about:blank");
  return page.goto(address);
}

/**
 * Opens a share link the way a person does: the address, whole, in the address bar. The
 * link's own screen hands the token over and loads the address again as the shared view.
 */
export async function openLink(page: Page, link: Link | string) {
  await visit(page, typeof link === "string" ? link : link.url);
  await expect(sharedChip(page)).toBeVisible();
}

/**
 * Waits for the screen a link gets when it opens nothing: no token, a wrong one, a page
 * that isn't shared, or no page at all. The same screen for each, with nothing of any page.
 */
export async function expectNoPage(page: Page) {
  await expect(page.getByRole("heading", { name: "This link doesn't open a page" })).toBeVisible();
  await expect(page.locator("iframe")).toHaveCount(0);
  await expect(sharedChip(page)).toHaveCount(0);
}

/**
 * Waits for a visitor's open tab to close: the link it was opened with stopped opening the
 * page, because sharing stopped, the link was replaced or the page was deleted. Every test
 * of that comes through here, so this is the one place that says what a closed tab looks
 * like: nothing of the page is left, and nothing more can be done with it.
 *
 * The tab loads its address again and lands on the link's own screen, the one a link that
 * opens nothing gets: so the page's title and agent are gone with it.
 */
export async function expectClosed(page: Page) {
  await expectNoPage(page);
  await expect(page.locator("iframe")).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Download data" })).toBeHidden();
}
