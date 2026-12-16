import { join } from "node:path";

/** Where the hub under test listens. */
export const hubPort = 4200;
export const hubURL = `http://127.0.0.1:${hubPort}`;

// One temporary directory holds everything a run makes. playwright.config.ts creates it
// and names it in the environment, which the workers inherit.
const runDir = () => process.env.HITOKOMA_E2E_DIR ?? "";

/** The hub's data directory: fresh for every run, so it never touches a real hub's. */
export const dataDir = () => join(runDir(), "data");

/** The owner's signed-in browser state, which global setup saves and every test starts with. */
export const ownerState = () => join(runDir(), "owner.json");
