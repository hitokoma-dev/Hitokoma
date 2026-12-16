// The hub's own screens follow the system's light or dark setting, as the sealed pages
// do: the ground, the logo and the page in its frame turn together.
import { expect, type Page, test } from "@playwright/test";
import { createPage } from "./escape-helpers";

const ground = (page: Page) => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
// The address the logo loaded from, once it has loaded.
const logo = (page: Page) =>
  page
    .locator(".logo img")
    .evaluate((img: HTMLImageElement) => (img.naturalWidth > 0 ? img.currentSrc : ""));

for (const [scheme, hub, file, sealed] of [
  ["light", "rgb(247, 245, 241)", /\/logo\.svg$/, "rgb(244, 245, 247)"],
  ["dark", "rgb(21, 17, 29)", /\/logo-dark\.svg$/, "rgb(10, 10, 11)"],
] as const) {
  test(`in ${scheme} mode the hub's ground, its logo and the page in its frame are ${scheme}`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: scheme });
    const name = await createPage("kit.tsx", { bars: [{ n: 3 }, { n: 5 }] });
    await page.goto("/");
    expect(await ground(page)).toBe(hub);
    await expect.poll(() => logo(page)).toMatch(file);
    await page.goto(`/p/${name}`);
    const frame = page.frameLocator("iframe");
    await expect(frame.getByTestId("title")).toBeVisible();
    expect(
      await frame.locator("body").evaluate((body) => getComputedStyle(body).backgroundColor),
    ).toBe(sealed);
  });
}
