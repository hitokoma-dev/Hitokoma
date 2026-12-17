#!/usr/bin/env node
// Publishes the npm packages that `go run ./packaging/npm` made. A version on npm can't be
// changed, so everything is checked before anything is sent: all seven packages are there,
// at one version, and a package npm already has at that version holds the same files. Then
// each system's package goes first, and `hitokoma`, which asks for them, last. A run that
// stopped partway can be run again: what npm has is left alone.
//
//   node packaging/npm/publish.mjs [folder, build/npm unless given] [npm publish's own flags]
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const registry = (process.env.npm_config_registry ?? "https://registry.npmjs.org").replace(
  /\/$/,
  "",
);

function stop(message) {
  console.error(message);
  process.exit(1);
}

/** Whether version a is newer than b: their numbers, then a release over its own tests. */
function newer(a, b) {
  const parts = (v) => {
    const [numbers, test] = v.split(/-(.*)/);
    return [...numbers.split(".").map(Number), test ? 0 : 1];
  };
  const [x, y] = [parts(a), parts(b)];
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

/** The packages in the folder, the systems' first, each with its folder and package.json. */
function packages(made) {
  const read = (folder) => {
    const file = join(made, folder, "package.json");
    if (!existsSync(file))
      stop(`${file} isn't there. Make the packages again: go run ./packaging/npm`);
    return { folder: join(made, folder), ...JSON.parse(readFileSync(file, "utf8")) };
  };
  const main = read("hitokoma");
  const systems = Object.entries(main.optionalDependencies).map(([name, version]) => {
    const p = read(name.split("/")[1]);
    const program = join(p.folder, "bin", p.os?.[0] === "win32" ? "hitokoma.exe" : "hitokoma");
    if (
      p.name !== name ||
      p.version !== version ||
      version !== main.version ||
      !existsSync(program)
    )
      stop(
        `${p.folder} isn't ${name} ${main.version} with its program. Make the packages again: go run ./packaging/npm`,
      );
    return p;
  });
  return [...systems, main];
}

const [given, ...flags] = process.argv.slice(2);
const made = resolve(given ?? "build/npm");
const packed = mkdtempSync(join(tmpdir(), "hitokoma-npm-"));
process.on("exit", () => rmSync(packed, { recursive: true, force: true }));

const all = packages(made);
const { version } = all.at(-1);
// A test version gets the tag "next". npm also makes the first version of a new package its
// "latest", whatever it's tagged, until a release takes that over.
const tag = version.includes("-") ? "next" : "latest";
const send = [];
for (const p of all) {
  const [{ filename }] = JSON.parse(
    execFileSync("npm", ["pack", p.folder, "--json", "--pack-destination", packed], {
      stdio: ["ignore", "pipe", "inherit"],
    }),
  );
  const file = join(packed, filename);
  const integrity = `sha512-${createHash("sha512").update(readFileSync(file)).digest("base64")}`;
  const there = await onNpm(p.name);
  const has = there?.versions?.[version]?.dist.integrity;
  if (has === integrity) {
    console.log(`npm has ${p.name} ${version} already`);
    continue;
  }
  if (has)
    stop(
      `npm has ${p.name} ${version} with other contents, and a version there can't be changed. ` +
        "Nothing was published; release a new version.",
    );
  const latest = there?.["dist-tags"]?.latest;
  if (tag === "latest" && latest && newer(latest, version))
    stop(
      `npm's latest ${p.name} is ${latest}, newer than ${version}. Nothing was published: ` +
        "it would become what people install.",
    );
  send.push({ name: p.name, file, fresh: !there });
}
// A name npm has never seen can still be refused, so a new `hitokoma` goes first: nobody
// installs it yet.
if (send.at(-1)?.name === "hitokoma" && send.at(-1).fresh) send.unshift(send.pop());
for (const { file } of send) {
  execFileSync("npm", ["publish", file, "--access", "public", "--tag", tag, ...flags], {
    stdio: "inherit",
  });
}
