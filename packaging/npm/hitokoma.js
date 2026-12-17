#!/usr/bin/env node
// The `hitokoma` command of the npm package. npm installs the program for this machine
// beside this package, as the one optional dependency whose system matches; this runs it
// with the same arguments, input and output, and ends as it ends.
"use strict";

const { spawn } = require("node:child_process");
const { constants } = require("node:os");

const name = `@hitokoma/${process.platform}-${process.arch}`;
const file = process.platform === "win32" ? "hitokoma.exe" : "hitokoma";

function fail(message) {
  console.error(message);
  process.exit(1);
}

let program;
try {
  program = require.resolve(`${name}/bin/${file}`);
} catch {
  const { optionalDependencies } = require("../package.json");
  fail(
    name in optionalDependencies
      ? `npm didn't install ${name}, which holds the program for this machine. ` +
          "Install hitokoma again without --omit=optional or --no-optional."
      : `Hitokoma has no npm package for ${process.platform} on ${process.arch}. ` +
          "Build it from source: https://github.com/hitokoma-dev/Hitokoma/blob/main/CONTRIBUTING.md#build-the-hub",
  );
}

const child = spawn(program, process.argv.slice(2), { stdio: "inherit", windowsHide: true });
child.on("error", (err) => fail(`Couldn't start ${program}: ${err.message}`));

// A client ends the command with SIGTERM: the program gets it, rather than being left
// running. Ctrl+C reaches the program from the terminal itself, so it's only waited for.
process.on("SIGINT", () => {});
for (const signal of ["SIGTERM", "SIGHUP"]) process.on(signal, () => child.kill(signal));

child.on("exit", (code, signal) => {
  process.exit(signal ? 128 + (constants.signals[signal] ?? 0) : code);
});
