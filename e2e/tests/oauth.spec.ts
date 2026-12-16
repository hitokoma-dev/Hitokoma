// An assistant in the cloud signs in to /mcp (internal/server/oauth.go): the owner presses
// Allow on the hub, the app trades its code for a token, and Revoke on the home screen
// ends its access.
//
// Sign-in needs a hub at an https address, so this file starts its own: the binary behind
// a small https proxy with a certificate made for the run. The proxy passes Host through
// and ends TLS the way nginx or a load balancer does, so this stands for a hosted hub too.
import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { request as forward } from "node:http";
import { createServer, type Server } from "node:https";
import { type AddressInfo, createServer as listener } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  type APIRequestContext,
  type Browser,
  expect,
  type Page,
  request,
  test,
} from "@playwright/test";
import { binary } from "../cli";
import { nobody } from "./share-helpers";

/** The app's own address, where the hub sends the owner back. It never leaves the test. */
const app = "https://app.example";
const callback = `${app}/callback`;

type Hub = { url: string; data: string; dir: string; hub: ChildProcess; proxy: Server };
let hub: Hub;

async function freePort(): Promise<number> {
  const probe = listener();
  await new Promise<void>((ok) => probe.listen(0, "127.0.0.1", ok));
  const { port } = probe.address() as AddressInfo;
  await new Promise((ok) => probe.close(ok));
  return port;
}

async function startHub(): Promise<Hub> {
  const dir = mkdtempSync(join(tmpdir(), "hitokoma-e2e-oauth-"));
  const key = join(dir, "key.pem");
  const cert = join(dir, "cert.pem");
  execFileSync(
    "openssl",
    ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1"]
      .concat(["-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1"])
      .concat(["-keyout", key, "-out", cert]),
    { stdio: "ignore" },
  );
  const hubPort = await freePort();
  const proxy = createServer({ key: readFileSync(key), cert: readFileSync(cert) }, (req, res) => {
    // Everything goes through as it came, Host included: proxy_set_header Host $host.
    const out = forward(
      { host: "127.0.0.1", port: hubPort, method: req.method, path: req.url, headers: req.headers },
      (back) => {
        res.writeHead(back.statusCode ?? 502, back.headers);
        back.pipe(res);
      },
    );
    out.on("error", () => res.writeHead(502).end());
    req.pipe(out);
  });
  await new Promise<void>((ok) => proxy.listen(0, "127.0.0.1", ok));
  const url = `https://127.0.0.1:${(proxy.address() as AddressInfo).port}`;
  const data = join(dir, "data");
  const child = spawn(
    binary,
    [
      "-addr",
      `127.0.0.1:${hubPort}`,
      "-data-dir",
      data,
      "-public-url",
      url,
      "-log-level",
      "warn",
      "-no-open",
    ],
    { stdio: "ignore" },
  );
  for (let i = 0; ; i++) {
    const up = await fetch(`http://127.0.0.1:${hubPort}/healthz`).then(
      (r) => r.ok,
      () => false,
    );
    if (up) break;
    if (i > 100) throw new Error("the https hub didn't start");
    await new Promise((ok) => setTimeout(ok, 100));
  }
  return { url, data, dir, hub: child, proxy };
}

test.beforeAll(async () => {
  hub = await startHub();
});

test.afterAll(async () => {
  hub.hub.kill();
  hub.proxy.close();
  rmSync(hub.dir, { recursive: true, force: true });
});

/** A browser that trusts the run's certificate and has signed in to nothing. */
async function freshPage(browser: Browser): Promise<Page> {
  const context = await browser.newContext({ ignoreHTTPSErrors: true, storageState: nobody });
  return context.newPage();
}

/** Signs this browser in to the https hub, with a link from `hitokoma login`. */
async function signIn(page: Page) {
  const out = execFileSync(binary, ["login", "-data-dir", hub.data], { encoding: "utf8" });
  const link = out.match(/^https:\/\/\S+\/signin#t=\S+$/m)?.[0];
  if (!link) throw new Error(`no sign-in link in the output of hitokoma login:\n${out}`);
  await page.goto(link);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(`${hub.url}/`);
}

/** The app's side: it registers, and later trades a code and calls /mcp, server to server. */
async function theApp(): Promise<{ api: APIRequestContext; clientID: string }> {
  const api = await request.newContext({ baseURL: hub.url, ignoreHTTPSErrors: true });
  const res = await api.post("/oauth/register", {
    data: {
      client_name: "Test App",
      redirect_uris: [callback],
      token_endpoint_auth_method: "none",
    },
  });
  expect(res.status()).toBe(201);
  return { api, clientID: (await res.json()).client_id };
}

/** Where the app sends the owner to sign in, with its PKCE verifier. */
function authorizeURL(clientID: string) {
  const verifier = randomBytes(32).toString("base64url");
  const q = new URLSearchParams({
    response_type: "code",
    client_id: clientID,
    redirect_uri: callback,
    state: "st-1",
    code_challenge: createHash("sha256").update(verifier).digest("base64url"),
    code_challenge_method: "S256",
    resource: `${hub.url}/mcp`,
    scope: "hitokoma",
  });
  return { url: `${hub.url}/oauth/authorize?${q}`, verifier };
}

/** Whether a bearer credential opens /mcp: its status for an MCP initialize. */
async function mcpStatus(api: APIRequestContext, token: string) {
  const res = await api.post("/mcp", {
    headers: { Authorization: `Bearer ${token}`, Accept: "application/json, text/event-stream" },
    data: {
      jsonrpc: "2.0",
      id: 1,
      method: "initialize",
      params: {
        protocolVersion: "2025-06-18",
        capabilities: {},
        clientInfo: { name: "e2e", version: "0" },
      },
    },
  });
  return res.status();
}

test("an app the owner allows reaches /mcp, until the owner revokes it", async ({ browser }) => {
  const { api, clientID } = await theApp();
  const page = await freshPage(browser);
  await signIn(page);
  // The app's callback: the hub's page goes there by itself after Allow.
  let reached: URL | undefined;
  await page.route(`${app}/**`, (route) => {
    reached = new URL(route.request().url());
    return route.fulfill({ contentType: "text/html", body: "<p>Back in the app</p>" });
  });

  const { url, verifier } = authorizeURL(clientID);
  await page.goto(url);
  await expect(
    page.getByRole("heading", { name: "Allow Test App (app.example) to use this hub?" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Allow" }).click();
  await expect(page.getByText("Back in the app")).toBeVisible();
  expect(reached?.searchParams.get("state")).toBe("st-1");
  expect(reached?.searchParams.get("iss")).toBe(hub.url);
  const code = reached?.searchParams.get("code") ?? "";

  const traded = await api.post("/oauth/token", {
    form: {
      grant_type: "authorization_code",
      code,
      client_id: clientID,
      redirect_uri: callback,
      code_verifier: verifier,
      resource: `${hub.url}/mcp`,
    },
  });
  expect(traded.status()).toBe(200);
  const access = (await traded.json()).access_token;
  expect(await mcpStatus(api, access)).toBe(200);

  await page.goto(`${hub.url}/`);
  await expect(page.getByRole("heading", { name: "Connected apps" })).toBeVisible();
  const row = page.getByRole("listitem").filter({ hasText: "Test App" });
  await expect(row).toContainText("signs in through app.example");
  await row.getByRole("button", { name: "Revoke" }).click();
  await expect(row.getByRole("status")).toContainText("Revoked");
  expect(await mcpStatus(api, access)).toBe(401);

  // After a reload the app is gone from the list.
  await page.reload();
  await expect(page.getByRole("heading", { name: "Connected apps" })).toHaveCount(0);
  await api.dispose();
});

test("Deny sends the owner nowhere: it offers a link back", async ({ browser }) => {
  const { api, clientID } = await theApp();
  const page = await freshPage(browser);
  await signIn(page);
  let reached = false;
  await page.route(`${app}/**`, (route) => {
    reached = true;
    return route.fulfill({ body: "" });
  });
  await page.goto(authorizeURL(clientID).url);
  await page.getByRole("button", { name: "Deny" }).click();
  await expect(page.getByRole("heading", { name: "Test App wasn't allowed" })).toBeVisible();
  const back = new URL(
    (await page.getByRole("link", { name: "Return to app.example" }).getAttribute("href")) ?? "",
  );
  expect(`${back.origin}${back.pathname}`).toBe(callback);
  expect(back.searchParams.get("error")).toBe("access_denied");
  expect(back.searchParams.get("state")).toBe("st-1");
  expect(back.searchParams.get("iss")).toBe(hub.url);
  await page.waitForLoadState("load");
  expect(reached).toBe(false);
  expect(page.url().startsWith(hub.url)).toBe(true);
  await api.dispose();
});

test("signed out, the Allow screen says how to sign in, and works after a reload", async ({
  browser,
}) => {
  const { api, clientID } = await theApp();
  const page = await freshPage(browser);
  const { url } = authorizeURL(clientID);
  await page.goto(url);
  await expect(
    page.getByRole("heading", { name: "Sign in to allow Test App (app.example)" }),
  ).toBeVisible();
  await expect(page.getByText("hitokoma login", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Allow" })).toHaveCount(0);

  await signIn(page);
  await page.goto(url);
  await expect(page.getByRole("button", { name: "Allow" })).toBeVisible();
  await api.dispose();
});
