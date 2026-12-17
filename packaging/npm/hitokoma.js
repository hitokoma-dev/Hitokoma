#!/usr/bin/env node
// The `hitokoma` command of the npm package. npm installs the program for this machine
// beside this package, as the one optional dependency whose system matches; this runs it
// with the same arguments, input and output, and ends as it ends.

const { spawn } = require("node:child_process");
const { constants } = require("node:os");
const { delimiter, dirname, join, normalize } = require("node:path");

const { optionalDependencies: versions } = require("../package.json");
const windows = process.platform === "win32";
const name = `@hitokoma/${process.platform}-${process.arch}`;

function fail(message) {
  console.error(message);
  process.exit(1);
}

if (!(name in versions)) {
  fail(
    `Hitokoma has no npm package for ${process.platform} on ${process.arch}. ` +
      "Build it from source: https://github.com/hitokoma-dev/Hitokoma/blob/main/CONTRIBUTING.md#build-the-hub",
  );
}

// The program of this very version: Node looks in the folders above too, where another
// install may have left its own.
let folder;
try {
  const found = require.resolve(`${name}/package.json`);
  const there = require(found);
  if (there.name === name && there.version === versions[name]) folder = dirname(found);
} catch {
  // Not installed: said below.
}
if (!folder) {
  fail(
    `npm didn't install ${name} ${versions[name]}, which holds the program for this machine. ` +
      "Install hitokoma again without --omit=optional or --no-optional.",
  );
}
const program = join(folder, "bin", windows ? "hitokoma.exe" : "hitokoma");

// npm puts the commands of the project it runs in, and of every folder above it, first on
// PATH. The program opens the sign-in page with the system's own opener and looks for
// assistants by name: a project's package mustn't answer for any of them.
const COMMANDS = /(^|[\\/])node_modules[\\/]+\.bin[\\/]*$/i;
const env = { ...process.env };
for (const key of Object.keys(env)) {
  if (key.toUpperCase() !== "PATH") continue;
  env[key] = env[key]
    .split(delimiter)
    .filter((dir) => !COMMANDS.test(normalize(dir.replaceAll('"', "").trim())))
    .join(delimiter);
}

const child = spawn(program, process.argv.slice(2), { stdio: "inherit", windowsHide: true, env });
child.on("error", (err) => fail(`Couldn't start ${program}: ${err.message}`));

// Whoever ends this ends the program with it, rather than leaving it running. On Windows
// the console tells both of Ctrl+C, and there are no other signals to pass on.
if (windows) process.on("SIGINT", () => {});
else for (const s of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(s, () => child.kill(s));

child.on("exit", (code, signal) => {
  process.exit(signal ? 128 + (constants.signals[signal] ?? 0) : code);
});
