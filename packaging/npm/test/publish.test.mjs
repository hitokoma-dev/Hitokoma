// The publish script, with a stand-in for npm's registry and for `npm publish`, which only
// writes down what it would have sent. `npm pack` is the real one.
import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { delimiter, dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const script = join(dirname(fileURLToPath(import.meta.url)), "..", "publish.mjs");
const options = { skip: process.platform === "win32" };
const systems = ["darwin-arm64", "linux-x64", "win32-x64"];
const names = [...systems.map((s) => `@hitokoma/${s}`), "hitokoma"];

/** Makes the packages at a version, and a registry that has what `has` says: for a name, its
 * versions with their integrity, and its latest; or a status to answer with. */
async function setUp(t, version, has = {}) {
  const dir = mkdtempSync(join(tmpdir(), "hitokoma-publish-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const make = (folder, described) => {
    mkdirSync(join(dir, "made", folder, "bin"), { recursive: true });
    writeFileSync(join(dir, "made", folder, "package.json"), JSON.stringify(described));
  };
  for (const s of systems) {
    const os = s.split("-")[0];
    make(s, { name: `@hitokoma/${s}`, version, os: [os] });
    const program = os === "win32" ? "hitokoma.exe" : "hitokoma";
    writeFileSync(join(dir, "made", s, "bin", program), "program");
  }
  const optionalDependencies = Object.fromEntries(names.slice(0, -1).map((n) => [n, version]));
  make("hitokoma", { name: "hitokoma", version, optionalDependencies });

  const npm = execFileSync("which", ["npm"], { encoding: "utf8" }).trim();
  const bin = join(dir, "bin");
  mkdirSync(bin);
  writeFileSync(
    join(bin, "npm"),
    `#!/bin/sh\nif [ "$1" != publish ]; then exec "${npm}" "$@"; fi\necho "$@" >> "${dir}/sent"\n`,
  );
  chmodSync(join(bin, "npm"), 0o755);

  const server = createServer((req, res) => {
    const there = has[decodeURIComponent(req.url.slice(1))];
    res.statusCode = typeof there === "number" ? there : there ? 200 : 404;
    const versions = Object.entries(there?.versions ?? {}).map(([v, integrity]) => [
      v,
      { dist: { integrity } },
    ]);
    res.end(
      JSON.stringify({
        "dist-tags": { latest: there?.latest },
        versions: Object.fromEntries(versions),
      }),
    );
  });
  await new Promise((done) => server.listen(0, "127.0.0.1", done));
  t.after(() => server.close());
  const env = {
    ...process.env,
    PATH: bin + delimiter + process.env.PATH,
    npm_config_registry: `http://127.0.0.1:${server.address().port}/`,
  };
  const integrity = (folder) => {
    const at = join(dir, "made", folder);
    const [{ filename }] = JSON.parse(
      execFileSync(npm, ["pack", at, "--json", "--pack-destination", dir], { encoding: "utf8" }),
    );
    return `sha512-${createHash("sha512")
      .update(readFileSync(join(dir, filename)))
      .digest("base64")}`;
  };
  const run = () =>
    new Promise((done) => {
      const args = [script, join(dir, "made"), "--provenance"];
      execFile(process.execPath, args, { env }, (err, stdout, stderr) => {
        const lines = existsSync(join(dir, "sent"))
          ? readFileSync(join(dir, "sent"), "utf8").trim().split("\n")
          : [];
        const sent = lines.map((line) => {
          const [, file, tag] = line.match(
            /([^/ ]+)\.tgz --access public --tag (\S+) --provenance$/,
          );
          return `${file} ${tag}`;
        });
        done({ code: err?.code ?? 0, said: stdout + stderr, sent });
      });
    });
  return { dir, has, integrity, run };
}

const older = { latest: "1.1.0", versions: { "1.1.0": "sha512-older" } };
const everyName = () => Object.fromEntries(names.map((n) => [n, structuredClone(older)]));

test("a release sends the systems' packages, then hitokoma, as latest", options, async (t) => {
  const { run } = await setUp(t, "1.2.0", everyName());
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.deepEqual(sent, [
    "hitokoma-darwin-arm64-1.2.0 latest",
    "hitokoma-linux-x64-1.2.0 latest",
    "hitokoma-win32-x64-1.2.0 latest",
    "hitokoma-1.2.0 latest",
  ]);
});

test("a test version is tagged next, and a new name goes first", options, async (t) => {
  const { run } = await setUp(t, "1.2.0-rc.1");
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.equal(sent.length, 4);
  assert.equal(sent[0], "hitokoma-1.2.0-rc.1 next");
});

test("run again, it sends only what npm lacks", options, async (t) => {
  const { has, integrity, run } = await setUp(t, "1.2.0", everyName());
  has["@hitokoma/darwin-arm64"].versions["1.2.0"] = integrity("darwin-arm64");
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.match(said, /npm has @hitokoma\/darwin-arm64 1\.2\.0 already/);
  assert.equal(sent.length, 3);
});

for (const [what, change, says] of [
  [
    "the same version with other contents",
    ({ has }) => (has["@hitokoma/win32-x64"].versions["1.2.0"] = "sha512-other"),
    /win32-x64 1\.2\.0 with other contents/,
  ],
  [
    "a newer latest",
    ({ has }) => (has.hitokoma.latest = "1.10.0"),
    /latest hitokoma is 1\.10\.0, newer than 1\.2\.0/,
  ],
  ["no answer", ({ has }) => (has.hitokoma = 503), /npm answered 503 about hitokoma/],
  [
    "a system's package missing",
    ({ dir }) => rmSync(join(dir, "made", "linux-x64"), { recursive: true }),
    /linux-x64\S* isn't there/,
  ],
  [
    "a program missing",
    ({ dir }) => rmSync(join(dir, "made", "win32-x64", "bin", "hitokoma.exe")),
    /isn't @hitokoma\/win32-x64 1\.2\.0 with its program/,
  ],
]) {
  test(`${what}: nothing is sent`, options, async (t) => {
    const set = await setUp(t, "1.2.0", everyName());
    change(set);
    const { code, said, sent } = await set.run();
    assert.equal(code, 1);
    assert.match(said, says);
    assert.deepEqual(sent, []);
  });
}
