// The kit's blocks in the sealed frame, as an owner sees them: the charts that need no
// history, the page's accent, the wash that says a figure just changed, the map, and the
// same page at phone width and in dark mode.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { createPage as createFromSource, pushData } from "./api";
import { createPage } from "./escape-helpers";

const numbers = {
  headline: "12 errors today, most of them from payments",
  errors: 12,
  spark: [4, 6, 5, 9, 7, 11, 10, 12],
  done: 2,
  of: 5,
  spent: 640,
  budget: 1000,
  parts: [
    { label: "Payments", value: 40 },
    { label: "Search", value: 25 },
    { label: "Auth", value: 15 },
    { label: "Billing", value: 10 },
    { label: "Email", value: 6 },
    { label: "Docs", value: 4 },
  ],
  severity: [
    { label: "High", value: 1, tone: "negative" },
    { label: "Medium", value: 2, tone: "warning" },
    { label: "Low", value: 1, tone: "neutral" },
  ],
  days: [
    { day: "Nov 16", n: 3 },
    { day: "Nov 17", n: 5 },
    { day: "Nov 18", n: 4 },
    { day: "Nov 19", n: 8 },
    { day: "Nov 20", n: 6 },
    { day: "Nov 21", n: 7 },
    { day: "Nov 22", n: 9 },
  ],
  // Days with nothing to draw: Recharts leaves out their bars, and the latest is still marked.
  quiet: [
    { day: "Nov 16", n: 3 },
    { day: "Nov 17", n: 0 },
    { day: "Nov 18", n: 4 },
    { day: "Nov 19", n: 0 },
    { day: "Nov 20", n: 6 },
    { day: "Nov 21", n: 7 },
    { day: "Nov 22", n: 12_345 },
  ],
  periods: [
    { week: "Days 1–7", current: 402, previous: 380 },
    { week: "Days 8–14", current: 451, previous: 402 },
    { week: "Days 15–21", current: 479, previous: 421 },
  ],
  rows: [
    { name: "checkout-api", history: [3, 4, 2, 5, 4, 6, 5, 7] },
    { name: "search-indexer", history: [1, 1, 2, 1, 3, 2, 2, 1] },
  ],
};

/** Errors anywhere on the hub's screen or in the sealed page, as the browser reports them. */
function errorsOf(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  return errors;
}

const dot = (page: Page) =>
  page
    .frameLocator("iframe")
    .locator(".hk-stat .hk-spark-dot")
    .evaluate((el) => getComputedStyle(el).backgroundColor);

test("charts that need no history draw what they're given, in the page's accent", async ({
  page,
}) => {
  const errors = errorsOf(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.emulateMedia({ colorScheme: "light" });
  const name = await createPage("numbers.tsx", numbers);
  await page.goto(`/p/${name}`);
  const frame = page.frameLocator("iframe");

  // A spark: one point per value, and a dot on the last.
  const line = frame.locator(".hk-stat .hk-spark-line");
  await expect(line).toHaveCount(1);
  expect(((await line.getAttribute("d")) ?? "").match(/[ML]/g)).toHaveLength(8);
  await expect(frame.locator(".hk-stat .hk-spark")).toHaveAttribute(
    "aria-label",
    "8 recent values, from 4 to 12",
  );
  // 2 of 5 is five segments with two filled; €640 of €1,000 is one bar with a target.
  const chores = frame.locator(".hk-meter").nth(0);
  await expect(chores).toContainText("2 of 5");
  await expect(chores.locator(".hk-meter-segment")).toHaveCount(5);
  await expect(chores.locator(".hk-meter-segment[data-on]")).toHaveCount(2);
  const budget = frame.locator(".hk-meter").nth(1);
  await expect(budget).toContainText("€640 of €1000, target €800");
  await expect(budget.locator(".hk-meter-segment")).toHaveCount(0);
  const [track, fill] = [
    await budget.locator(".hk-meter-track").boundingBox(),
    await budget.locator(".hk-meter-fill").boundingBox(),
  ];
  expect(Math.round(((fill?.width ?? 0) / (track?.width ?? 1)) * 100)).toBe(64);
  await expect(budget.locator(".hk-meter-target")).toHaveCount(1);

  // Six parts: the four largest keep their places, and the two smallest are "Other".
  const legend = frame.locator(".hk-breakdown-legend").first().locator("li");
  await expect(legend).toHaveCount(5);
  await expect(legend.nth(0)).toContainText("Payments");
  await expect(legend.nth(0)).toContainText("40%");
  await expect(legend.nth(4)).toContainText("Other");
  await expect(legend.nth(4)).toContainText("2 more");
  const parts = frame.locator(".hk-breakdown-bar").first().locator("> span");
  await expect(parts).toHaveCount(5);
  const [payments, auth] = [await parts.nth(0).boundingBox(), await parts.nth(2).boundingBox()];
  // 40 against 15, give or take the gaps between parts.
  expect((payments?.width ?? 0) / (auth?.width ?? 1)).toBeGreaterThan(2.4);
  expect((payments?.width ?? 0) / (auth?.width ?? 1)).toBeLessThan(2.9);

  // Parts that are states take the colours of the Status dots for the same states.
  const severity = frame.getByTestId("severity");
  const swatches = severity.locator(".hk-breakdown-legend i");
  const segments = severity.locator(".hk-breakdown-bar > span");
  const dots = frame.getByTestId("dots").locator(".hk-status");
  await expect(swatches).toHaveCount(3);
  await expect(segments).toHaveCount(3);
  const paint = (el: Element) => getComputedStyle(el).backgroundColor;
  for (let i = 0; i < 3; i++) {
    const status = await dots
      .nth(i)
      .evaluate((el) => getComputedStyle(el, "::before").backgroundColor);
    expect(await swatches.nth(i).evaluate(paint)).toBe(status);
    expect(await segments.nth(i).evaluate(paint)).toBe(status);
  }

  // The trend ends in a dot with its last value, and a table cell holds a sparkline.
  await expect(frame.getByTestId("area").locator(".hk-trend-end")).toHaveText("9");
  await expect(frame.locator(".hk-trend-dot")).toHaveCount(1);

  // One series of bars: the latest in the accent with its value above it, the rest
  // lighter. The two zero days draw no bar, and the latest is still the one marked.
  const bars = frame.getByTestId("bars");
  await expect(bars.locator(".hk-trend-end")).toHaveText("€12,345.00");
  const fills = await bars
    .locator(".recharts-bar-rectangle path")
    .evaluateAll((els) => els.map((el) => getComputedStyle(el).fill));
  expect(fills).toHaveLength(5);
  expect(fills[4]).toBe("rgb(36, 72, 255)");
  expect(fills[0]).not.toBe(fills[4]);
  const [top, label] = [
    await bars.locator(".recharts-bar-rectangle path").nth(4).boundingBox(),
    await bars.locator(".hk-trend-end").boundingBox(),
  ];
  expect((label?.y ?? 0) + (label?.height ?? 0)).toBeLessThanOrEqual(top?.y ?? 0);

  // Two periods: the one that matters takes the accent though it's listed second, the
  // muted one is grey, and the legend keeps the series' order in the text colour.
  const periods = frame.getByTestId("periods");
  const fillsOf = (n: number) =>
    periods
      .locator(".recharts-bar")
      .nth(n)
      .locator(".recharts-bar-rectangle path")
      .evaluateAll((els) => [...new Set(els.map((el) => getComputedStyle(el).fill))]);
  expect(await fillsOf(0)).toEqual(["rgb(214, 216, 223)"]);
  expect(await fillsOf(1)).toEqual(["rgb(36, 72, 255)"]);
  await expect(periods.locator(".recharts-legend-item-text")).toHaveText([
    "Previous 30 days",
    "Last 30 days",
  ]);
  const legendInk = await periods
    .locator(".hk-trend-legend")
    .evaluateAll((els) => [...new Set(els.map((el) => getComputedStyle(el).color))]);
  expect(legendInk).toEqual(["rgb(75, 79, 92)"]);
  // Its tooltip's words are in the text colour too: the muted grey is too light to read.
  await periods
    .locator(".recharts-bar")
    .nth(0)
    .locator(".recharts-bar-rectangle path")
    .first()
    .hover();
  const tip = periods.locator(".recharts-tooltip-item");
  await expect(tip).toHaveCount(2);
  const tipInk = await tip.evaluateAll((els) => [
    ...new Set(els.map((el) => getComputedStyle(el).color)),
  ]);
  expect(tipInk).toHaveLength(1);
  expect(tipInk[0]).not.toBe("rgb(214, 216, 223)");
  expect(tipInk[0]).not.toBe("rgb(36, 72, 255)");
  await expect(frame.locator(".hk-table .hk-spark")).toHaveCount(2);

  // A theme colour class paints, faintly.
  const tint = await frame
    .getByTestId("tint")
    .evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(tint).not.toBe("rgba(0, 0, 0, 0)");

  // Blue unless the page says otherwise; an accent from the data repaints the marks, and
  // the figure that changed washes once.
  expect(await dot(page)).toBe("rgb(36, 72, 255)");
  await expect(frame.locator(".hk-stat-value [data-fresh]")).toHaveCount(0);
  const res = await pushData(name, {
    data: { ...numbers, errors: 13, accent: "teal" },
    data_as_of: new Date().toISOString(),
  });
  expect(res.status).toBe(200);
  await expect(frame.locator(".hk-stat-value").first()).toHaveText("13");
  await expect.poll(() => dot(page)).toBe("rgb(0, 143, 134)");
  await expect(frame.locator(".hk-stat-value [data-fresh]")).toHaveCount(1);
  expect(errors).toEqual([]);
});

test("at phone width nothing spills, and in dark mode the marks take their dark shades", async ({
  page,
}) => {
  const errors = errorsOf(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ colorScheme: "dark" });
  const name = await createPage("numbers.tsx", numbers);
  await page.goto(`/p/${name}`);
  const frame = page.frameLocator("iframe");
  await expect(frame.getByTestId("area").locator(".hk-trend-end")).toHaveText("9");
  await expect(frame.getByTestId("bars").locator(".hk-trend-end")).toHaveText("€12,345.00");
  const sealed = page.frames().find((f) => f.url().includes("/frame/"));
  const fits = await sealed?.evaluate(() => {
    const width = document.documentElement.clientWidth;
    // Inside its chart, not only the page: the chart clips what spills past its edge.
    const inView = (el: Element | null) => {
      const box = el?.getBoundingClientRect();
      const chart = el?.closest("svg")?.getBoundingClientRect();
      return box && chart ? box.left >= chart.left && box.right <= chart.right : false;
    };
    return {
      wide: document.documentElement.scrollWidth <= width,
      end: inView(document.querySelector('[data-testid="area"] .hk-trend-end')),
      latest: inView(document.querySelector('[data-testid="bars"] .hk-trend-end')),
    };
  });
  expect(fits).toEqual({ wide: true, end: true, latest: true });
  expect(await dot(page)).toBe("rgb(95, 124, 245)");
  expect(errors).toEqual([]);
});

const mapPage = `import { usePageData } from "hitokoma";
import { Page } from "hitokoma/blocks";
import { WorldMap } from "hitokoma/map";

type Pin = { name: string; lat: number; lng: number };
type Data = { one: Pin[]; two: Pin[]; three: Pin[]; sales: { country: string; value: number }[] };
export default function Maps() {
  const d = usePageData<Data>();
  return (
    <Page accent="violet">
      <div data-testid="sales">
        <WorldMap countries={d.sales.map((s) => ({ name: s.country, value: s.value }))} />
      </div>
      <div data-testid="one"><WorldMap pins={d.one} /></div>
      <div data-testid="two">
        <WorldMap pins={d.two} routes={[{ from: d.two[0].name, to: d.two[1].name, label: "Pacific" }]} />
      </div>
      <div data-testid="three">
        <WorldMap pins={d.three} routes={[{ from: d.three[0].name, to: d.three[1].name }]} />
      </div>
    </Page>
  );
}
`;
const mapData = {
  sales: [
    { country: "Germany", value: 120000 },
    { country: "USA", value: 90000 },
    { country: "004", value: 50000 },
    { country: "Kosovo", value: 20000 },
    { country: "Atlantis", value: 1 },
    { country: "constructor", value: 2 },
  ],
  one: [{ name: "Wrocław plant", lat: 51.11, lng: 17.03 }],
  two: [
    { name: "Tokyo", lat: 35.68, lng: 139.69 },
    { name: "San Francisco", lat: 37.77, lng: -122.42 },
  ],
  // Names a loose match would make the same: a route must still join the two.
  three: [
    { name: "東京", lat: 35.68, lng: 139.69 },
    { name: "大阪", lat: 34.69, lng: 135.5 },
  ],
};

test("a map shades countries by name, alias and code, light and dark, with a pin and a route across the 180° line", async ({
  page,
}) => {
  const errors = errorsOf(page);
  const name = `map-${Date.now()}`;
  await createFromSource({
    name,
    title: "Maps",
    style: "report",
    source: mapPage,
    sample_data: mapData,
  });
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto(`/p/${name}`);
  const frame = page.frameLocator("iframe");

  const sales = frame.getByTestId("sales");
  await expect(sales.locator(".hk-map-country").first()).toBeVisible();
  expect(await sales.locator(".hk-map-country").count()).toBeGreaterThan(150);
  await expect(sales.locator(".hk-map-country[data-value]")).toHaveCount(4);
  await expect(sales.getByText("Not on the map: Atlantis, constructor")).toBeVisible();
  // Each value is said in words too, for a screen reader.
  await expect(sales.locator(".hk-sr li")).toHaveCount(4);
  const fill = () =>
    sales
      .locator(".hk-map-country[data-value]")
      .first()
      .evaluate((el) => getComputedStyle(el).fill);
  const light = await fill();
  await page.emulateMedia({ colorScheme: "dark" });
  await expect.poll(fill).not.toBe(light);

  // One pin: a region around it, with countries in view, not a blank map.
  const one = frame.getByTestId("one");
  await expect(one.locator(".hk-map-pin circle")).toHaveCount(1);
  await expect(one.locator(".hk-map-pin text")).toHaveText("Wrocław plant");
  const inView = await one.locator("svg").evaluate((svg) => {
    const box = svg.getBoundingClientRect();
    return [...svg.querySelectorAll(".hk-map-country")].filter((p) => {
      const r = p.getBoundingClientRect();
      return (
        r.width > 4 &&
        r.right > box.left &&
        r.left < box.right &&
        r.bottom > box.top &&
        r.top < box.bottom
      );
    }).length;
  });
  expect(inView).toBeGreaterThan(3);

  // A route across the 180° line is one unbroken line: the map turns to the Pacific
  // rather than cut it in two at its edges.
  const route = frame.getByTestId("two").locator(".hk-map-route");
  await expect(route).toHaveCount(1);
  const drawn = await route.evaluate((p) => ({
    moves: (p.getAttribute("d")?.match(/M/g) ?? []).length,
    length: (p as SVGPathElement).getTotalLength(),
  }));
  expect(drawn.moves).toBe(1);
  expect(drawn.length).toBeGreaterThan(100);
  // Tokyo to Osaka, named in Japanese, is a line between the two.
  const short = frame.getByTestId("three").locator(".hk-map-route");
  expect(await short.evaluate((p) => (p as SVGPathElement).getTotalLength())).toBeGreaterThan(20);
  expect(errors).toEqual([]);
});

test("a page without a map never downloads it, and a page with one does", async ({ page }) => {
  const imports: Record<string, string> = JSON.parse(
    readFileSync(
      join(import.meta.dirname, "..", "..", "internal", "kit", "dist", "v1", "importmap.json"),
      "utf8",
    ),
  ).imports;
  const mapFile = imports["hitokoma/map"];
  expect(mapFile).toBeTruthy();
  const requested: string[] = [];
  page.on("request", (r) => requested.push(new URL(r.url()).pathname));

  const plain = await createPage("numbers.tsx", numbers);
  await page.goto(`/p/${plain}`);
  await expect(page.frameLocator("iframe").getByTestId("area").locator(".hk-trend-end")).toHaveText(
    "9",
  );
  expect(requested.filter((p) => p === mapFile)).toEqual([]);

  // The control: a page with a map does download it.
  const mapped = `map-${Date.now()}`;
  await createFromSource({ name: mapped, title: "Maps", source: mapPage, sample_data: mapData });
  await page.goto(`/p/${mapped}`);
  await expect(page.frameLocator("iframe").locator(".hk-map-country").first()).toBeVisible();
  expect(requested).toContain(mapFile);
});
