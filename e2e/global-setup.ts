import { chromium } from "@playwright/test";
import { startAttacker } from "./attacker";
import { agentKey } from "./cli";
import { ownerState } from "./hub";
import { signIn } from "./signin";

// Gets the agents' key, signs the owner in with a real browser and saves that browser's
// state for the tests to start from, and starts the attacker the escape tests leak to.
// The hub is already up: Playwright starts it (webServer) before this runs. The returned
// function stops the attacker.
export default async function globalSetup() {
  process.env.HITOKOMA_E2E_KEY = agentKey();
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    await signIn(page);
    await page.context().storageState({ path: ownerState() });
  } finally {
    await browser.close();
  }
  return startAttacker();
}
