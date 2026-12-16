// Running the Python package and the example that uses it, against the hub under test.
import { execFileSync, spawn } from "node:child_process";
import { resolve } from "node:path";
import { test } from "@playwright/test";
import { hubURL } from "../hub";

const repo = resolve(import.meta.dirname, "..", "..");

/** The Python package, and the example agent built on it. Each is a uv project. */
export const sdk = resolve(repo, "sdk", "python");
export const example = resolve(repo, "examples", "incident-tracker");

/**
 * Skips the test when uv isn't installed, except in CI and when taking the README's
 * pictures (make screenshot), where it must be.
 */
export function needsUV() {
  let haveUV = true;
  try {
    execFileSync("uv", ["--version"]);
  } catch {
    haveUV = false;
  }
  const must = process.env.CI || process.env.HITOKOMA_SHOT;
  test.skip(!haveUV && !must, "uv isn't installed: the Python package can't be run");
}

/** How a script ended, and what it printed. */
export type Ran = { code: number | null; out: string; err: string };

/**
 * Runs a Python script in a uv project's environment, as its user would: `uv run`, with
 * the hub's address and key in the environment. cwd is where the script keeps its own
 * files, away from the repository. The lock file is used as it is, and no bytecode is
 * written beside the sources.
 */
export function python(
  project: string,
  script: string,
  run: { cwd: string; page: string; args?: string[] },
): Promise<Ran> {
  return new Promise((done, failed) => {
    const child = spawn(
      "uv",
      ["run", "--frozen", "--project", project, "python", script, ...(run.args ?? [])],
      {
        cwd: run.cwd,
        env: {
          ...process.env,
          HITOKOMA_URL: hubURL,
          HITOKOMA_KEY: process.env.HITOKOMA_E2E_KEY,
          HITOKOMA_PAGE: run.page,
          PYTHONDONTWRITEBYTECODE: "1",
          PYTHONUNBUFFERED: "1",
          MODEL: "", // the example answers from its rules: no model is called
        },
      },
    );
    let out = "";
    let err = "";
    child.stdout.on("data", (chunk) => {
      out += chunk;
    });
    child.stderr.on("data", (chunk) => {
      err += chunk;
    });
    child.on("error", failed);
    child.on("close", (code) => done({ code, out, err }));
  });
}
