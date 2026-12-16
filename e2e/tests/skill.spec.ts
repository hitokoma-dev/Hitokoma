// The skill's scripts (SKILLS/hitokoma/scripts), against the hub under test, the way an
// assistant without the hub's MCP tools uses them: make a page, send its data, hear the
// owner and answer.
import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { expect, test } from "@playwright/test";
import { hubURL } from "../hub";
import { conversation, ownerSends, stored } from "./chat-helpers";

const scripts = resolve(import.meta.dirname, "..", "..", "SKILLS", "hitokoma", "scripts");

type Ran = { code: number | null; out: string; err: string };

/** Runs one of the skill's scripts with the system python3, as an assistant would. */
function run(script: string, args: string[], stdin?: string): Promise<Ran> {
  return new Promise((done, failed) => {
    const child = spawn("python3", [join(scripts, script), ...args], {
      env: {
        ...process.env,
        HITOKOMA_URL: hubURL,
        HITOKOMA_KEY: process.env.HITOKOMA_E2E_KEY,
        PYTHONDONTWRITEBYTECODE: "1",
      },
    });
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
    child.stdin.end(stdin ?? "");
  });
}

const page = `import { usePageData } from "hitokoma";
import { Headline, Page, RankedBars, Section } from "hitokoma/blocks";

type Data = { headline: string; disks: { mount: string; used: number }[] };

export default function Disks() {
  const data = usePageData<Data>();
  return (
    <Page accent="teal">
      <Headline title={data.headline} />
      <Section title="How full each disk is">
        <RankedBars items={data.disks.map((d) => ({ label: d.mount, value: d.used }))} max={100} />
      </Section>
    </Page>
  );
}
`;

const schema = `{"type": "object", "required": ["headline", "disks"], "properties": {
  "headline": {"type": "string"},
  "disks": {"type": "array", "items": {"type": "object", "properties": {
    "mount": {"type": "string"}, "used": {"type": "number"}}}}}}`;

// 61.0 and the key order are kept as written: the script sends the file's own text.
const sample = `{"headline": "/ is 61% full, the fullest of 2 disks", "disks": [{"used": 61.0, "mount": "/"}, {"mount": "/boot", "used": 12}]}`;

test.describe("the skill's scripts", () => {
  let scratch = "";

  test.beforeEach(({ browserName }) => {
    test.skip(browserName !== "chromium", "the scripts are the same in every browser");
    let havePython = true;
    try {
      execFileSync("python3", ["--version"]);
    } catch {
      havePython = false;
    }
    test.skip(!havePython && !process.env.CI, "python3 isn't installed");
    scratch = mkdtempSync(join(tmpdir(), "hitokoma-skill-"));
  });
  test.afterEach(() => {
    if (scratch) rmSync(scratch, { recursive: true, force: true });
  });

  test("hk.py makes a page with its data, and asks when that data was true", async () => {
    const name = `disks-${randomUUID().slice(0, 8)}`;
    writeFileSync(join(scratch, "page.tsx"), page);
    writeFileSync(join(scratch, "schema.json"), schema);
    writeFileSync(join(scratch, "data.json"), sample);
    const [tsx, shape, data] = ["page.tsx", "schema.json", "data.json"].map((f) =>
      join(scratch, f),
    );
    const rest = [
      "--title",
      "Disk usage",
      "--style",
      "monitor",
      "--agent",
      "disk-check",
      "--name",
      name,
    ];

    // A file's data is never stamped as fresh by the script itself, and a page needs
    // something to show: both are said before the hub is asked, and nothing is made.
    const undated = await run("hk.py", ["create", tsx, shape, "--data", data, ...rest]);
    expect(undated.code).toBe(1);
    expect(undated.err).toContain("--data and --data-as-of go together");
    const empty = await run("hk.py", ["create", tsx, shape, ...rest]);
    expect(empty.code).toBe(1);
    expect(empty.err).toContain("give the page something to show");
    const none = await run("hk.py", ["request", "GET", `/api/v1/pages/${name}`]);
    expect(none.code).toBe(1);
    expect(none.err).toContain("HTTP 404");

    const made = await run("hk.py", [
      "create",
      tsx,
      shape,
      "--data",
      data,
      "--data-as-of",
      "now",
      ...rest,
    ]);
    expect(made.code, made.err).toBe(0);
    expect(JSON.parse(made.out)).toMatchObject({ name, revision: 1, shows_sample: false });
    // 61.0 and the key order are kept as written, in the data as in a sample.
    const got = await run("hk.py", ["request", "GET", `/api/v1/pages/${name}`]);
    expect(got.out).toContain(
      `"data":{"headline":"/ is 61% full, the fullest of 2 disks","disks":[{"used":61.0,"mount":"/"}`,
    );
    // The preview is off on the test hub, as on every hub until its owner turns it on:
    // the script says so, and how, and writes nothing.
    const look = await run("hk.py", [
      "view",
      name,
      "--width",
      "phone",
      "--out",
      join(scratch, "seen"),
    ]);
    expect(look.code).toBe(1);
    expect(look.err).toContain("hitokoma preview on");
    expect(existsSync(join(scratch, "seen"))).toBe(false);
  });

  test("hk.py makes a page and sends its data, listen.py hears the owner, and the reply is stored", async () => {
    test.slow(); // a button's answer can wait one 10-second chat wait to be seen
    const name = `disks-${randomUUID().slice(0, 8)}`;
    writeFileSync(join(scratch, "page.tsx"), page);
    writeFileSync(join(scratch, "schema.json"), schema);
    writeFileSync(join(scratch, "sample.json"), sample);

    const status = await run("hk.py", ["status"]);
    expect(status.code, status.err).toBe(0);
    expect(status.out).toContain(`answers at ${hubURL}`);

    const files = ["page.tsx", "schema.json", "sample.json"].map((f) => join(scratch, f));
    const made = await run("hk.py", [
      "create",
      ...files,
      "--title",
      "Disk usage",
      "--style",
      "monitor",
      "--agent",
      "disk-check",
      "--name",
      name,
    ]);
    expect(made.code, made.err).toBe(0);
    expect(JSON.parse(made.out)).toMatchObject({
      name,
      revision: 1,
      page_url: `${hubURL}/p/${name}`,
    });
    const got = await run("hk.py", ["request", "GET", `/api/v1/pages/${name}`]);
    expect(got.out).toContain(
      `"sample_data":{"headline":"/ is 61% full, the fullest of 2 disks","disks":[{"used":61.0,"mount":"/"}`,
    );

    // Data in the wrong shape: refused with the reason, and exit code 1.
    const wrong = await run(
      "hk.py",
      ["request", "PUT", `/api/v1/pages/${name}/data`, "-"],
      '{"data": {"headline": "x", "disks": "full"}, "data_as_of": "now"}',
    );
    expect(wrong.code).toBe(1);
    expect(wrong.err).toContain("HTTP 422");
    expect(wrong.err).toContain("disks");
    const pushed = await run(
      "hk.py",
      ["request", "PUT", `/api/v1/pages/${name}/data`, "-"],
      '{"data": {"headline": "/ is 70% full", "disks": [{"mount": "/", "used": 70}]}, "data_as_of": "now"}',
    );
    expect(pushed.code, pushed.err).toBe(0);
    expect(JSON.parse(pushed.out)).toMatchObject({ name, freshness: { run_status: "complete" } });

    // A button's answer is collected first, then the chat, where the owner sees the agent
    // listening while it waits.
    const button = run("listen.py", [name, "--action", "acknowledge"]);
    await expect.poll(async () => (await conversation(name)).answers).toBe("now");
    expect((await ownerSends(name, { action: "acknowledge", item: "/" })).status).toBe(201);
    const pressed = await button;
    expect(pressed.code, pressed.err).toBe(0);
    expect(JSON.parse(pressed.out)).toMatchObject({ page: name, action: "acknowledge", item: "/" });

    const listening = run("listen.py", [name, "--action", "acknowledge"]);
    await expect.poll(async () => (await conversation(name)).answers).toBe("now");
    expect((await ownerSends(name, { text: "How full is /?" })).status).toBe(201);
    const heard = await listening;
    expect(heard.code, heard.err).toBe(0);
    const message = JSON.parse(heard.out);
    expect(message).toMatchObject({ page: name, text: "How full is /?" });
    expect(heard.err).toContain(`/api/v1/messages/${message.id}/reply`);

    const replied = await run(
      "hk.py",
      ["request", "POST", `/api/v1/messages/${message.id}/reply`, "-"],
      '{"text": "/ is 70% full."}',
    );
    expect(replied.code, replied.err).toBe(0);
    expect(await stored(name)).toContain("agent: / is 70% full.");
  });

  test("hk.py says what to do when there's no hub, and never sends this machine's key elsewhere", async () => {
    const ran = await new Promise<Ran>((done) => {
      const child = spawn("python3", [join(scripts, "hk.py"), "status"], {
        env: { ...process.env, HITOKOMA_URL: hubURL, HITOKOMA_KEY: "", HITOKOMA_DATA_DIR: scratch },
      });
      let err = "";
      child.stderr.on("data", (chunk) => {
        err += chunk;
      });
      child.on("close", (code) => done({ code, out: "", err }));
    });
    expect(ran.code).toBe(2);
    expect(ran.err).toContain("set HITOKOMA_URL and HITOKOMA_KEY together");
  });
});
