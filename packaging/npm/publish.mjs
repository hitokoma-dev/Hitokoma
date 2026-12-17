#!/usr/bin/env node
// Publishes the npm packages that `go run ./packaging/npm` made. A version on npm can't be
// changed, so everything is checked before anything is sent: all seven packages are there,
// at one version, and a package npm already has at that version holds the same files. Then
// each system's package goes first, and `hitokoma`, which asks for them, last. A run that
// stopped partway can be run again: what npm has is left alone.
//
//   node packaging/npm/publish.mjs [folder, build/npm unless given] [--dry-run] [--provenance]
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const registry = (process.env.npm_config_registry ?? "https://registry.npmjs.org").replace(
  /\/$/,
  "",
);

/** The systems with a package: the ones packaging/npm/main.go makes. */
const SYSTEMS = [
  "darwin-arm64",
  "darwin-x64",
  "linux-arm64",
  "linux-x64",
  "win32-arm64",
  "win32-x64",
];

function stop(message) {
  console.error(message);
  process.exit(1);
}

/** A version's numbers, as 0.4.1 or its test 0.4.1-rc.1, which comes before it; undefined
 * for any other version, such as a development build's. */
function numbers(version) {
  const found = /^(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?$/.exec(version);
  return found?.slice(1).map((n) => (n === undefined ? Infinity : Number(n)));
}

/** Whether version a is newer than b. */
function newer(a, b) {
  const [x, y] = [numbers(a) ?? [], numbers(b) ?? []];
  const i = x.findIndex((n, at) => n !== y[at]);
  return i >= 0 && x[i] > y[i];
}

/** What npm has under a name; undefined when it has nothing. A failed look isn't a no. */
async function onNpm(name) {
  const res = await fetch(`${registry}/${name.replace("/", "%2f")}`, {
    headers: { "cache-control": "no-cache" },
  });
  if (res.status === 404) return undefined;
  if (!res.ok)
    stop(`npm answered ${res.status} about ${name}. Nothing was published; run this again.`);
  return res.json();
}

const again = "Make the packages again: go run ./packaging/npm";

/** The packages in the folder, the systems' first: each one's package.json, with its folder
 * and the path of the program in it. */
function packages(made) {
  const read = (folder, name, program) => {
    const at = join(made, folder);
    const file = join(at, "package.json");
    if (!existsSync(file)) stop(`${file} isn't there. ${again}`);
    const p = JSON.parse(readFileSync(file, "utf8"));
    if (p.name !== name) stop(`${at} isn't ${name}. ${again}`);
    return { ...p, folder: at, program: `bin/${program}` };
  };
  const main = read("hitokoma", "hitokoma", "hitokoma.js");
  if (main.bin?.hitokoma !== main.program) stop(`${main.folder} has no hitokoma command. ${again}`);
  const systems = SYSTEMS.map((system) => {
    const [os, cpu] = system.split("-");
    const name = `@hitokoma/${system}`;
    const p = read(system, name, os === "win32" ? "hitokoma.exe" : "hitokoma");
    const asked = main.optionalDependencies?.[name];
    if (
      p.version !== main.version ||
      asked !== main.version ||
      p.os?.[0] !== os ||
      p.cpu?.[0] !== cpu
    )
      stop(`${p.folder} isn't ${name} as hitokoma ${main.version} asks for it. ${again}`);
    return p;
  });
  return [...systems, main];
}

const [given, ...flags] = process.argv.slice(2);
// The tag and the registry are this script's to choose: they're what it checks against.
const other = flags.find((flag) => !/^--(dry-run|provenance|otp=\d+)$/.test(flag));
if (other) stop(`${other} isn't a flag this takes: --dry-run, --provenance or --otp=<code>`);
const made = resolve(given ?? "build/npm");
const packed = mkdtempSync(join(tmpdir(), "hitokoma-npm-"));
process.on("exit", () => rmSync(packed, { recursive: true, force: true }));

const all = packages(made);
const { version } = all.at(-1);
if (!numbers(version) && !flags.includes("--dry-run"))
  stop(`${version} isn't a release or its test. Make the packages at one, as 0.4.1 or 0.4.1-rc.1.`);
// A test version gets the tag "next". npm also makes the first version of a new package its
// "latest", whatever it's tagged, until a release takes that over.
const tag = version.includes("-") ? "next" : "latest";
// All of them to that registry, whatever npm's settings say: a scope set there would take
// hitokoma, which has none, to its own.
const to = [`--registry=${registry}/`, `--@hitokoma:registry=${registry}/`, "--scope="];
const send = [];
for (const p of all) {
  const [{ filename, files }] = JSON.parse(
    execFileSync("npm", ["pack", p.folder, "--json", "--pack-destination", packed], {
      stdio: ["ignore", "pipe", "inherit"],
    }),
  );
  const program = files.find(({ path }) => path === p.program);
  if (!program?.size || !(program.mode & 0o111))
    stop(`${p.name}, packed, doesn't hold its program, ${p.program}. ${again}`);
  const file = join(packed, filename);
  const integrity = `sha512-${createHash("sha512").update(readFileSync(file)).digest("base64")}`;
  const there = await onNpm(p.name);
  const has = there?.versions?.[version];
  const tagged = there?.["dist-tags"]?.[tag];
  // A tag on a version this can't place among the others stays where it is.
  const behind = !tagged || !numbers(version) || newer(version, tagged);
  if (has && has.dist?.integrity !== integrity)
    stop(
      `npm has ${p.name} ${version} with other contents, and a version there can't be changed. ` +
        "Nothing was published. If the same Node and npm made these, release a new version.",
    );
  if (has) {
    console.log(`npm has ${p.name} ${version} already`);
    if (tagged !== version && behind)
      console.error(
        `Its "${tag}" is ${tagged ?? "unset"}. To move it: npm dist-tag add ${p.name}@${version} ${tag} ${to.join(" ")}`,
      );
    continue;
  }
  if (!behind)
    stop(
      `npm's ${tag} ${p.name} is ${tagged}, which isn't older than ${version}. Nothing was published: ` +
        "it would become what people install.",
    );
  send.push({ name: p.name, file });
}
for (const { name, file } of send) {
  try {
    execFileSync("npm", ["publish", file, "--access", "public", "--tag", tag, ...to, ...flags], {
      stdio: "inherit",
    });
  } catch {
    stop(
      `npm didn't take ${name} ${version}. Once that's put right, run this again: it sends what's left.`,
    );
  }
}
