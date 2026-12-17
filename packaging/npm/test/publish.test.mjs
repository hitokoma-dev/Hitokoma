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
const systems = [
  "darwin-arm64",
  "darwin-x64",
  "linux-arm64",
  "linux-x64",
  "win32-arm64",
  "win32-x64",
];
const names = [...systems.map((s) => `@hitokoma/${s}`), "hitokoma"];

/** Makes the packages at a version, and a registry that has what `has` says: for a name, its
 * versions with their integrity, its latest and its next; or a status to answer with. */
async function setUp(t, version, has = {}) {
  const dir = mkdtempSync(join(tmpdir(), "hitokoma-publish-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const make = (folder, described) => {
    mkdirSync(join(dir, "made", folder, "bin"), { recursive: true });
    writeFileSync(join(dir, "made", folder, "package.json"), JSON.stringify(described));
  };
  for (const s of systems) {
    const [os, cpu] = s.split("-");
    make(s, { name: `@hitokoma/${s}`, version, os: [os], cpu: [cpu] });
    const program = os === "win32" ? "hitokoma.exe" : "hitokoma";
    writeFileSync(join(dir, "made", s, "bin", program), "program", { mode: 0o755 });
  }
  const optionalDependencies = Object.fromEntries(names.slice(0, -1).map((n) => [n, version]));
  const command = { hitokoma: "bin/hitokoma.js" };
  make("hitokoma", { name: "hitokoma", version, bin: command, optionalDependencies });
  writeFileSync(join(dir, "made", "hitokoma", "bin", "hitokoma.js"), "launcher", { mode: 0o755 });

  const npm = execFileSync("which", ["npm"], { encoding: "utf8" }).trim();
  const bin = join(dir, "bin");
  mkdirSync(bin);
  writeFileSync(
    join(bin, "npm"),
    `#!/bin/sh\nif [ "$1" != publish ]; then exec "${npm}" "$@"; fi\n` +
      `if [ -f "${dir}/refuse" ]; then case "$2" in *$(cat "${dir}/refuse")*) exit 1; esac; fi\necho "$@" >> "${dir}/sent"\n`,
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
        "dist-tags": { latest: there?.latest, next: there?.next },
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
  const run = (flag = "--provenance") =>
    new Promise((done) => {
      const args = [script, join(dir, "made"), flag];
      execFile(process.execPath, args, { env }, (err, stdout, stderr) => {
        const lines = existsSync(join(dir, "sent"))
          ? readFileSync(join(dir, "sent"), "utf8").trim().split("\n")
          : [];
        const sent = lines.map((line) => {
          const [, file, tag] = line.match(
            /([^/ ]+)\.tgz --access public --tag (\S+) --registry=(\S+) --@hitokoma:registry=\3 --scope= --provenance$/,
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

const inOrder = (version, tag) =>
  [...systems.map((s) => `hitokoma-${s}`), "hitokoma"].map((n) => `${n}-${version} ${tag}`);

test("a release sends the systems' packages, then hitokoma, as latest", options, async (t) => {
  const { run } = await setUp(t, "1.2.0", everyName());
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.deepEqual(sent, inOrder("1.2.0", "latest"));
});

test("a test version is tagged next, new names too", options, async (t) => {
  const { run } = await setUp(t, "1.2.0-rc.1");
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.deepEqual(sent, inOrder("1.2.0-rc.1", "next"));
});

test("stopped partway, hitokoma isn't out, and the next run sends the rest", options, async (t) => {
  const { dir, has, integrity, run } = await setUp(t, "1.2.0");
  writeFileSync(join(dir, "refuse"), "linux-arm64");
  const first = await run();
  assert.equal(first.code, 1);
  assert.match(first.said, /npm didn't take @hitokoma\/linux-arm64 1\.2\.0.*run this again/);
  assert.deepEqual(first.sent, inOrder("1.2.0", "latest").slice(0, 2));
  for (const s of systems.slice(0, 2))
    has[`@hitokoma/${s}`] = { latest: "1.2.0", versions: { "1.2.0": integrity(s) } };
  rmSync(join(dir, "refuse"));
  const second = await run();
  assert.equal(second.code, 0, second.said);
  assert.deepEqual(second.sent, inOrder("1.2.0", "latest"));
});

test("run again, it sends only what npm lacks", options, async (t) => {
  const { has, integrity, run } = await setUp(t, "1.2.0", everyName());
  has["@hitokoma/darwin-arm64"].versions["1.2.0"] = integrity("darwin-arm64");
  const { code, said, sent } = await run();
  assert.equal(code, 0, said);
  assert.match(said, /npm has @hitokoma\/darwin-arm64 1\.2\.0 already/);
  assert.match(
    said,
    /npm dist-tag add @hitokoma\/darwin-arm64@1\.2\.0 latest --registry=\S+ --@hitokoma:registry=\S+ --scope=/,
  );
  assert.deepEqual(sent, inOrder("1.2.0", "latest").slice(1));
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
    /latest hitokoma is 1\.10\.0, which isn't older than 1\.2\.0/,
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
    /@hitokoma\/win32-x64, packed, doesn't hold its program/,
  ],
  [
    "a launcher missing",
    ({ dir }) => rmSync(join(dir, "made", "hitokoma", "bin", "hitokoma.js")),
    /hitokoma, packed, doesn't hold its program, bin\/hitokoma\.js/,
  ],
  [
    "a program left out of its package",
    ({ dir }) => {
      const file = join(dir, "made", "linux-x64", "package.json");
      writeFileSync(file, JSON.stringify({ ...JSON.parse(readFileSync(file)), files: ["lib"] }));
    },
    /@hitokoma\/linux-x64, packed, doesn't hold its program/,
  ],
  [
    "no hitokoma command",
    ({ dir }) => {
      const file = join(dir, "made", "hitokoma", "package.json");
      writeFileSync(file, JSON.stringify({ ...JSON.parse(readFileSync(file)), bin: {} }));
    },
    /has no hitokoma command/,
  ],
  [
    "a system hitokoma doesn't ask for",
    ({ dir }) =>
      writeFileSync(
        join(dir, "made", "hitokoma", "package.json"),
        JSON.stringify({
          name: "hitokoma",
          version: "1.2.0",
          bin: { hitokoma: "bin/hitokoma.js" },
          optionalDependencies: {},
        }),
      ),
    /isn't @hitokoma\/darwin-arm64 as hitokoma 1\.2\.0 asks for it/,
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

test("an older test version doesn't take next back", options, async (t) => {
  const { has, integrity, run } = await setUp(t, "1.2.0-rc.2", everyName());
  for (const name of names) has[name].next = "1.2.0-rc.10";
  const missing = await run();
  assert.equal(missing.code, 1);
  assert.match(
    missing.said,
    /next @hitokoma\/darwin-arm64 is 1\.2\.0-rc\.10, which isn't older than 1\.2\.0-rc\.2/,
  );
  for (const name of names) has[name].next = "1.3.0-beta.1";
  const unplaced = await run();
  assert.equal(unplaced.code, 1);
  assert.match(unplaced.said, /1\.3\.0-beta\.1, which isn't older than/);
  for (const name of names)
    has[name].versions["1.2.0-rc.2"] = integrity(name.replace("@hitokoma/", ""));
  const there = await run();
  assert.equal(there.code, 0, there.said);
  assert.doesNotMatch(there.said, /dist-tag/);
  assert.deepEqual([...missing.sent, ...unplaced.sent, ...there.sent], []);
});

test("a development build is only rehearsed", options, async (t) => {
  const { run } = await setUp(t, "0.0.0-dev");
  const { code, said, sent } = await run();
  assert.equal(code, 1);
  assert.match(said, /0\.0\.0-dev isn't a release or its test/);
  assert.deepEqual(sent, []);
});

test("another tag or registry isn't taken: nothing is sent", options, async (t) => {
  const { run } = await setUp(t, "1.2.0", everyName());
  for (const flag of ["--tag=beta", "--registry=https://example.com/"]) {
    const { code, said, sent } = await run(flag);
    assert.equal(code, 1);
    assert.match(said, /isn't a flag this takes/);
    assert.deepEqual(sent, []);
  }
});
