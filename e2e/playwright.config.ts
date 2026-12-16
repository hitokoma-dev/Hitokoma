import { existsSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { defineConfig, devices } from "@playwright/test";
import { binary } from "./cli";
import { dataDir, hubPort, hubURL, ownerState } from "./hub";

// The hub under test is the real binary on its own port and a fresh data directory, so it
// never touches a hub on 8080 or its data. Workers load this file again; the environment
// variable keeps them on the same directory.
process.env.HITOKOMA_E2E_DIR ??= mkdtempSync(join(tmpdir(), "hitokoma-e2e-"));

if (!existsSync(binary)) {
  throw new Error(`${binary} is missing: build the hub first. The tests never build it.`);
}

export default defineConfig({
  testDir: "tests",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: "list",
  globalSetup: "./global-setup.ts",
  globalTeardown: "./global-teardown.ts",
  // Every test starts as the owner, signed in: global setup saves that state.
  use: { baseURL: hubURL, storageState: ownerState(), trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"] } },
    { name: "firefox", use: { ...devices["Desktop Firefox"] } },
    // WebKit needs system libraries a machine may not have, so it runs only when asked,
    // the escape tests alone, for example in Playwright's Docker image.
    ...(process.env.HITOKOMA_E2E_WEBKIT
      ? [{ name: "webkit", use: { ...devices["Desktop Safari"] }, testMatch: /escape\.spec\.ts/ }]
      : []),
  ],
  webServer: {
    // Its output is not a terminal here, so it prints no key and no sign-in link: global
    // setup asks for both through the command line.
    command: `"${binary}" -addr 127.0.0.1:${hubPort} -data-dir "${dataDir()}" -log-level warn`,
    url: `${hubURL}/healthz`,
    reuseExistingServer: false,
    stdout: "ignore",
    stderr: "pipe",
  },
});
