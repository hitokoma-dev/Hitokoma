import { execFileSync } from "node:child_process";
import { resolve } from "node:path";
import { dataDir } from "./hub";

/** The hub's binary. The tests run it as built and never build it. */
export const binary = resolve(import.meta.dirname, "..", "bin", "hitokoma");

/** Runs the hitokoma command line against the hub's data directory, as its owner would. */
export function hitokoma(...args: string[]) {
  return execFileSync(binary, [...args, "-data-dir", dataDir()], { encoding: "utf8" });
}

/** Makes the agents' key and returns it. The key made before stops working, so call it once. */
export function agentKey() {
  const out = hitokoma("key");
  const key = out.match(/^hk_[\w-]+$/m)?.[0];
  if (!key) throw new Error(`no key in the output of hitokoma key:\n${out}`);
  return key;
}

/** Makes a sign-in link, which works once. */
export function signInLink() {
  const out = hitokoma("login");
  const link = out.match(/^https?:\/\/\S+\/signin#t=\S+$/m)?.[0];
  if (!link) throw new Error(`no sign-in link in the output of hitokoma login:\n${out}`);
  return link;
}
