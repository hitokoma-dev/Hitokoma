// Every style's guide example, rendered with the sample beside it in the guide, as a model
// that copies them would get them: no errors in light or dark, and nothing wider than a
// phone. The Go tests compile and lint the same examples; this sees them drawn.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { createPage } from "./api";

const styles = ["brief", "report", "monitor", "records", "decision", "app", "freeform"];
const guide = (style: string) =>
  readFileSync(
    join(import.meta.dirname, "..", "..", "internal", "guide", "text", `${style}.md`),
    "utf8",
  );

function errorsOf(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  return errors;
}

for (const style of styles) {
  test(`the ${style} example renders its sample, light and dark, at a phone's width`, async ({
    page,
  }) => {
    const text = guide(style);
    const source = text.match(/```tsx\n([\s\S]*?)```/)?.[1] ?? "";
    const sample = JSON.parse(text.match(/```json\n([\s\S]*?)```/)?.[1] ?? "{}");
    expect(source).toContain("export default");
    const errors = errorsOf(page);
    const name = `guide-${style}-${Date.now()}`;
    // A freeform page sets its own title, in its own look.
    const title = style === "freeform" ? "h1" : ".hk-title";
    await createPage({ name, title: `The ${style} example`, style, source, sample_data: sample });

    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width: 1280, height: 900 });
      await page.goto(`/p/${name}`);
      const frame = page.frameLocator("iframe");
      await expect(frame.locator(title)).toBeVisible();
      await expect(frame.locator(title)).not.toBeEmpty();
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/p/${name}`);
    await expect(page.frameLocator("iframe").locator(title)).toBeVisible();
    const sealed = page.frames().find((f) => f.url().includes("/frame/"));
    const fits = await sealed?.evaluate(
      () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
    );
    expect(fits).toBe(true);
    expect(errors).toEqual([]);
  });
}
