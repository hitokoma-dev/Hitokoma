// The `hitokoma` command npm installs, with a stand-in for the program: a script that says
// what it was started with. A script can't stand in for a .exe, so Windows is left to
// main_test.go and scripts/npm-check.py, which run the real one.
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const name = `@hitokoma/${process.platform}-${process.arch}`;
const options = { skip: process.platform === "win32" };

/** Lays the packages out as npm does, with program as the program; returns the launcher. */
function installed(t, { called = name, version = "1.0.0", beside = true, program = "" }) {
  const top = mkdtempSync(join(tmpdir(), "hitokoma-launcher-"));
  t.after(() => rmSync(top, { recursive: true, force: true }));
  const main = join(top, "inner", "node_modules", "hitokoma");
  const system = join(beside ? join(main, "node_modules") : join(top, "node_modules"), name);
  mkdirSync(join(main, "bin"), { recursive: true });
  mkdirSync(join(system, "bin"), { recursive: true });
  const described = { name: "hitokoma", optionalDependencies: { [name]: "1.0.0" } };
  writeFileSync(join(main, "package.json"), JSON.stringify(described));
  writeFileSync(join(system, "package.json"), JSON.stringify({ name: called, version }));
  copyFileSync(join(here, "..", "hitokoma.js"), join(main, "bin", "hitokoma.js"));
  const file = join(system, "bin", "hitokoma");
  writeFileSync(file, `#!${process.execPath}\n${program}`);
  chmodSync(file, 0o755);
  return join(main, "bin", "hitokoma.js");
}

test(
  "the program gets the arguments and input, and its exit code is the command's",
  options,
  (t) => {
    const program =
      'process.stdin.on("data", (d) => console.log(process.argv.slice(2).join(" "), String(d)));' +
      'process.stdin.on("end", () => process.exit(7));';
    const ran = spawnSync(process.execPath, [installed(t, { program }), "mcp", "-first-run"], {
      input: "hello",
      encoding: "utf8",
    });
    assert.equal(ran.stdout, "mcp -first-run hello\n");
    assert.equal(ran.status, 7);
  },
);

test("a project's own commands are off the program's PATH", options, (t) => {
  const launcher = installed(t, { program: "console.log(process.env.PATH)" });
  const path = [
    "/work/app/node_modules/.bin",
    "/work/node_modules/.bin/",
    "/work/node_modules/.bin/.",
    "/work/node_modules/app/../.bin",
    "\\work\\Node_Modules\\.BIN\\",
    '"/work/my app/node_modules/.bin"',
    "/usr/bin",
    "/bin",
  ];
  const ran = spawnSync(process.execPath, [launcher], {
    env: { PATH: path.join(delimiter) },
    encoding: "utf8",
  });
  assert.equal(ran.stdout.trim(), ["/usr/bin", "/bin"].join(delimiter));
});

test("another version's program, found in a folder above, isn't run", options, (t) => {
  const program = 'console.log("ran")';
  const other = installed(t, { program, version: "0.9.0", beside: false });
  const ran = spawnSync(process.execPath, [other], { encoding: "utf8" });
  assert.equal(ran.status, 1);
  assert.equal(ran.stdout, "");
  assert.match(ran.stderr, /npm didn't install @hitokoma\/\S+ 1\.0\.0/);
  const another = installed(t, { program, called: "@hitokoma/another" });
  assert.equal(spawnSync(process.execPath, [another], { encoding: "utf8" }).stdout, "");
  const same = installed(t, { program, beside: false });
  assert.equal(spawnSync(process.execPath, [same], { encoding: "utf8" }).stdout, "ran\n");
});

for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) {
  test(`${signal} to the command alone ends the program`, options, async (t) => {
    const launcher = installed(t, {
      program: "console.log(process.pid); setInterval(() => {}, 1e3);",
    });
    // In a process group of its own, so that nothing it started outlives the test.
    const command = spawn(process.execPath, [launcher], {
      stdio: ["ignore", "pipe", "inherit"],
      detached: true,
    });
    t.after(() => {
      try {
        process.kill(-command.pid, "SIGKILL");
      } catch {
        // All ended.
      }
    });
    const late = new Promise((done) => setTimeout(done, 10_000, "still running").unref());
    const started = new Promise((done) => command.stdout.once("data", (d) => done(Number(d))));
    const pid = await Promise.race([started, late]);
    assert.ok(pid > 0, "the program didn't start");
    const alive = () => {
      try {
        return process.kill(pid, 0);
      } catch {
        return false;
      }
    };
    assert.ok(alive());
    const ended = new Promise((done) => command.once("exit", (code) => done(code)));
    command.kill(signal);
    const numbers = { SIGHUP: 1, SIGINT: 2, SIGTERM: 15 };
    assert.equal(await Promise.race([ended, late]), 128 + numbers[signal]);
    assert.ok(!alive());
  });
}
