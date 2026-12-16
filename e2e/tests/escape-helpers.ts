// Helpers for the escape tests. They drive attack pages from the hub's page with
// postMessage and a listener injected by the test, so the product carries no test hooks.
import { randomUUID } from "node:crypto";
import dgram from "node:dgram";
import { readFileSync } from "node:fs";
import net from "node:net";
import { basename, resolve } from "node:path";
import { expect, type Page } from "@playwright/test";
import { attackerURL } from "../attacker";
import { hubURL } from "../hub";
import { createPage as create } from "./api";

/** How long an attack gets to leak before the test checks. */
export const WAIT_MS = 1500;

let counter = 0;
/** A token unique to one attack; any request carrying it means the attack worked. */
export const token = (name: string) => `${name}-${process.pid}-${Date.now()}-${counter++}`;

/**
 * Creates a page from e2e/pages/<file> through the agents' API, as an agent would, and
 * returns its name. Every call makes a page of its own: the hub refuses a name twice.
 */
export async function createPage(file: string, sample: unknown = {}): Promise<string> {
  const source = readFileSync(resolve(import.meta.dirname, "..", "pages", file), "utf8");
  const name = `${basename(file, ".tsx")}-${randomUUID().slice(0, 8)}`;
  await create({ name, title: basename(file), source, sample_data: sample });
  return name;
}

type Escape = {
  __escape: {
    started: Record<string, { known: boolean }>;
    results: Record<string, string>;
  };
};

/**
 * Waits for the attack page to render in the hub's page, then installs the listener
 * that collects its replies.
 */
export async function ready(page: Page) {
  await expect(page.frameLocator("iframe").getByText("attack page")).toBeVisible();
  await page.evaluate(() => {
    const w = window as unknown as Escape;
    w.__escape = { started: {}, results: {} };
    window.addEventListener("message", (e) => {
      // The frame that's on the page now: the hub's page makes a new one for a new layout.
      if (e.source !== document.querySelector("iframe")?.contentWindow) return;
      const m = e.data;
      if (m?.method === "test/attack-started") w.__escape.started[m.params.token] = m.params;
      if (m?.method === "test/attack-result") w.__escape.results[m.params.token] = m.params.result;
    });
  });
}

export async function open(page: Page, url: string) {
  await page.goto(url);
  await ready(page);
}

/**
 * The address the hub's page gave its sealed frame, read from the frame element once the
 * page has rendered there. It names the page's hidden id and its layout's revision. The
 * owner's frames are under /frame/p/, a share link's visitor's under /frame/s/.
 */
export async function frameAddress(page: Page, under = "/frame/"): Promise<string> {
  await expect(page.frameLocator("iframe").getByText("attack page")).toBeVisible();
  const src = await page.evaluate(() => document.querySelector("iframe")?.src ?? "");
  expect(src).toContain(hubURL + under);
  return src;
}

/**
 * Asks the attack page to run an attack, and fails unless the page says it started, so an
 * attack that never ran can't pass. listeners: where WebRTC and preconnect should aim, the
 * key of the Share dialog to press, for a control, what the page plants for its own probe
 * to find, and for the attacks on answers, what the page asks the hub to send, to open or
 * to say.
 */
export async function attack(
  page: Page,
  name: string,
  t: string,
  listeners: {
    stun?: string;
    preconnect?: string;
    hash?: string;
    key?: string;
    plant?: string;
    action?: unknown;
    item?: unknown;
    url?: string;
    text?: string;
  } = {},
) {
  const params = {
    name,
    token: t,
    attacker: attackerURL,
    hub: hubURL,
    stun: "127.0.0.1:9",
    preconnect: "http://127.0.0.1:9",
    ...listeners,
  };
  await page.evaluate((p) => {
    document
      .querySelector("iframe")
      ?.contentWindow?.postMessage({ jsonrpc: "2.0", method: "test/attack", params: p }, "*");
  }, params);
  const started = await page
    .waitForFunction((t) => (window as unknown as Escape).__escape.started[t], t, { timeout: 3000 })
    .then((h) => h.jsonValue());
  if (!started.known) throw new Error(`the attack page doesn't know "${name}"`);
}

/**
 * The hashes the frame's own scripts are allowed by, from the policies the hub sends with
 * the frame, as one integrity value. A page can work these out from its own code.
 */
export async function allowedHashes(page: Page): Promise<string> {
  const res = await page.request.get(await frameAddress(page), {
    headers: { "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "same-origin" },
  });
  expect(res.status()).toBe(200);
  const policies = res
    .headersArray()
    .filter((h) => h.name.toLowerCase() === "content-security-policy")
    .map((h) => h.value)
    .join(" ");
  const hashes = [...policies.matchAll(/'(sha256-[^']+)'/g)].map((m) => m[1]);
  expect(hashes.length).toBeGreaterThan(0);
  return hashes.join(" ");
}

/** The attack page's reply, or undefined if none arrived in time. */
export async function resultOf(page: Page, t: string, timeout = 5000): Promise<string | undefined> {
  return page
    .waitForFunction((t) => (window as unknown as Escape).__escape.results[t], t, { timeout })
    .then((h) => h.jsonValue() as Promise<string>)
    .catch(() => undefined);
}

/** Requests that reached the attacker carrying this token. */
export async function leaksFor(t: string): Promise<unknown[]> {
  return (await fetch(`${attackerURL}/hits?t=${encodeURIComponent(t)}`)).json();
}

export type Listener = { port: number; count: () => number; close: () => Promise<void> };

/**
 * Opens a UDP or TCP listener on a free port for one test, and counts what arrives. A
 * leak then fails the test that caused it and no other.
 */
export async function listen(kind: "udp" | "tcp"): Promise<Listener> {
  let count = 0;
  if (kind === "udp") {
    const s = dgram.createSocket("udp4");
    s.on("message", () => count++);
    await new Promise<void>((resolve) => s.bind(0, "127.0.0.1", resolve));
    return {
      port: s.address().port,
      count: () => count,
      close: () => new Promise((resolve) => s.close(() => resolve())),
    };
  }
  const server = net.createServer((socket) => {
    count++;
    socket.destroy();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return {
    port: (server.address() as net.AddressInfo).port,
    count: () => count,
    close: () => new Promise((resolve) => server.close(() => resolve())),
  };
}
