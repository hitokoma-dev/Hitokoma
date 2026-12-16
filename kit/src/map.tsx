// "hitokoma/map": a map of the world drawn as plain SVG from country outlines bundled into
// this module (Natural Earth, public domain, via world-atlas). No tiles and no network, so
// it works in the sealed frame. A module of its own, so only pages that draw a map
// download the outlines.
import { type GeoProjection, geoEqualEarth, geoMercator, geoNaturalEarth1, geoPath } from "d3-geo";
import type { Feature, FeatureCollection, Geometry, MultiPoint } from "geojson";
import { type ReactNode, useLayoutEffect, useMemo, useRef, useState } from "react";
import { feature } from "topojson-client";
import type { GeometryCollection } from "topojson-specification";
import atlas from "world-atlas/countries-110m.json";

type Country = Feature<Geometry, { name: string }>;

const world = feature(
  atlas,
  atlas.objects.countries as GeometryCollection<{ name: string }>,
) as FeatureCollection<Geometry, { name: string }>;

// Matching ignores case, accents and punctuation: "Côte d'Ivoire" is "cote d ivoire".
const normal = (s: string) =>
  s
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, " ")
    .trim();

// ISO 3166-1 alpha-2, alpha-3 and numeric codes for every country in the outlines, written
// from the standard and checked against world-atlas's own numeric IDs (each must name its
// country there; a test in e2e/tests/styles.spec.ts looks some up). Kosovo, Northern
// Cyprus and Somaliland have no numeric code in the atlas and are found by name; Kosovo's
// user-assigned XK and XKX are aliases below.
const CODES =
  "AF AFG 004|AL ALB 008|DZ DZA 012|AO AGO 024|AQ ATA 010|AR ARG 032|AM ARM 051|AU AUS 036|" +
  "AT AUT 040|AZ AZE 031|BS BHS 044|BD BGD 050|BY BLR 112|BE BEL 056|BZ BLZ 084|BJ BEN 204|" +
  "BT BTN 064|BO BOL 068|BA BIH 070|BW BWA 072|BR BRA 076|BN BRN 096|BG BGR 100|BF BFA 854|" +
  "BI BDI 108|KH KHM 116|CM CMR 120|CA CAN 124|CF CAF 140|TD TCD 148|CL CHL 152|CN CHN 156|" +
  "CO COL 170|CG COG 178|CR CRI 188|HR HRV 191|CU CUB 192|CY CYP 196|CZ CZE 203|CI CIV 384|" +
  "CD COD 180|DK DNK 208|DJ DJI 262|DO DOM 214|EC ECU 218|EG EGY 818|SV SLV 222|GQ GNQ 226|" +
  "ER ERI 232|EE EST 233|ET ETH 231|FK FLK 238|FJ FJI 242|FI FIN 246|TF ATF 260|FR FRA 250|" +
  "GA GAB 266|GM GMB 270|GE GEO 268|DE DEU 276|GH GHA 288|GR GRC 300|GL GRL 304|GT GTM 320|" +
  "GN GIN 324|GW GNB 624|GY GUY 328|HT HTI 332|HN HND 340|HU HUN 348|IS ISL 352|IN IND 356|" +
  "ID IDN 360|IR IRN 364|IQ IRQ 368|IE IRL 372|IL ISR 376|IT ITA 380|JM JAM 388|JP JPN 392|" +
  "JO JOR 400|KZ KAZ 398|KE KEN 404|KW KWT 414|KG KGZ 417|LA LAO 418|LV LVA 428|LB LBN 422|" +
  "LS LSO 426|LR LBR 430|LY LBY 434|LT LTU 440|LU LUX 442|MK MKD 807|MG MDG 450|MW MWI 454|" +
  "MY MYS 458|ML MLI 466|MR MRT 478|MX MEX 484|MD MDA 498|MN MNG 496|ME MNE 499|MA MAR 504|" +
  "MZ MOZ 508|MM MMR 104|NA NAM 516|NP NPL 524|NL NLD 528|NC NCL 540|NZ NZL 554|NI NIC 558|" +
  "NE NER 562|NG NGA 566|KP PRK 408|NO NOR 578|OM OMN 512|PK PAK 586|PS PSE 275|PA PAN 591|" +
  "PG PNG 598|PY PRY 600|PE PER 604|PH PHL 608|PL POL 616|PT PRT 620|PR PRI 630|QA QAT 634|" +
  "RO ROU 642|RU RUS 643|RW RWA 646|SS SSD 728|SA SAU 682|SN SEN 686|RS SRB 688|SL SLE 694|" +
  "SK SVK 703|SI SVN 705|SB SLB 090|SO SOM 706|ZA ZAF 710|KR KOR 410|ES ESP 724|LK LKA 144|" +
  "SD SDN 729|SR SUR 740|SE SWE 752|CH CHE 756|SY SYR 760|TW TWN 158|TJ TJK 762|TZ TZA 834|" +
  "TH THA 764|TL TLS 626|TG TGO 768|TT TTO 780|TN TUN 788|TR TUR 792|TM TKM 795|UG UGA 800|" +
  "UA UKR 804|AE ARE 784|GB GBR 826|US USA 840|UY URY 858|UZ UZB 860|VU VUT 548|VE VEN 862|" +
  "VN VNM 704|EH ESH 732|YE YEM 887|ZM ZMB 894|ZW ZWE 716|SZ SWZ 748";

// Common names for countries the outlines spell differently.
const ALIASES: Record<string, string> = {
  usa: "United States of America",
  "united states": "United States of America",
  america: "United States of America",
  uk: "United Kingdom",
  "great britain": "United Kingdom",
  britain: "United Kingdom",
  "czech republic": "Czechia",
  "russian federation": "Russia",
  korea: "South Korea",
  "republic of korea": "South Korea",
  "korea republic of": "South Korea",
  dprk: "North Korea",
  "ivory coast": "Côte d'Ivoire",
  "democratic republic of the congo": "Dem. Rep. Congo",
  "dr congo": "Dem. Rep. Congo",
  drc: "Dem. Rep. Congo",
  "republic of the congo": "Congo",
  "dominican republic": "Dominican Rep.",
  "central african republic": "Central African Rep.",
  "bosnia and herzegovina": "Bosnia and Herz.",
  bosnia: "Bosnia and Herz.",
  "equatorial guinea": "Eq. Guinea",
  "south sudan": "S. Sudan",
  "solomon islands": "Solomon Is.",
  "falkland islands": "Falkland Is.",
  "western sahara": "W. Sahara",
  "north macedonia": "Macedonia",
  eswatini: "eSwatini",
  swaziland: "eSwatini",
  "east timor": "Timor-Leste",
  turkiye: "Turkey",
  "viet nam": "Vietnam",
  "lao pdr": "Laos",
  burma: "Myanmar",
  holland: "Netherlands",
  "the netherlands": "Netherlands",
  uae: "United Arab Emirates",
  "syrian arab republic": "Syria",
  "iran islamic republic of": "Iran",
  "moldova republic of": "Moldova",
  "tanzania united republic of": "Tanzania",
  "bolivia plurinational state of": "Bolivia",
  "venezuela bolivarian republic of": "Venezuela",
  "north cyprus": "N. Cyprus",
  "northern cyprus": "N. Cyprus",
  "state of palestine": "Palestine",
  "the bahamas": "Bahamas",
  "the gambia": "Gambia",
  "french southern and antarctic lands": "Fr. S. Antarctic Lands",
  xk: "Kosovo",
  xkx: "Kosovo",
};

const byName = new Map<string, Country>();
const byId = new Map<string, Country>();
for (const f of world.features as Country[]) {
  byName.set(normal(f.properties.name), f);
  if (f.id !== undefined) byId.set(String(f.id).padStart(3, "0"), f);
}
const byCode = new Map<string, string>();
for (const entry of CODES.split("|")) {
  const [a2, a3, num] = entry.split(" ");
  byCode.set(a2.toLowerCase(), num);
  byCode.set(a3.toLowerCase(), num);
}

/**
 * The shortest stretch of longitude that holds every one given, as [west, east]: across
 * the 180° line when that way is shorter, in which case east is past 180.
 */
function shortestSpan(lngs: number[]): [number, number] {
  const sorted = [...new Set(lngs)].sort((a, b) => a - b);
  const first = sorted[0] ?? 0;
  const last = sorted[sorted.length - 1] ?? 0;
  // The widest gap between neighbouring places, counting the one across the 180° line,
  // is what the map leaves out.
  let gap = first + 360 - last;
  let span: [number, number] = [first, last];
  for (let i = 1; i < sorted.length; i++) {
    const [a, b] = [sorted[i - 1] ?? 0, sorted[i] ?? 0];
    if (b - a > gap) {
      gap = b - a;
      span = [b, a + 360];
    }
  }
  return span;
}

/** The country a name, alias or ISO code (numeric, alpha-2 or alpha-3) refers to. */
function find(key: string | number): Country | undefined {
  const raw = String(key).trim();
  if (/^\d{1,3}$/.test(raw)) return byId.get(raw.padStart(3, "0"));
  const k = normal(raw);
  // Own entries only: "constructor" is a name some data will send.
  const alias = Object.hasOwn(ALIASES, k) ? ALIASES[k] : undefined;
  if (alias) return byName.get(normal(alias));
  const named = byName.get(k);
  if (named) return named;
  const code = byCode.get(k);
  return code ? byId.get(code) : undefined;
}

type Tone = "neutral" | "emphasis" | "warning" | "negative" | "positive";
type Place = { lat: number; lng: number };
type Pin = Place & { name: string; label?: string; tone?: Tone };
type Route = {
  from: string | Place;
  to: string | Place;
  label?: string;
  tone?: Tone;
  dashed?: boolean;
};

const toneColour: Record<Tone, string> = {
  neutral: "var(--foreground)",
  emphasis: "var(--emphasis)",
  warning: "var(--warning)",
  negative: "var(--negative)",
  positive: "var(--positive)",
};
// Five shades from the muted ground to the accent, so light and dark both work.
const SHADES = [20, 36, 54, 74, 94].map(
  (p) => `color-mix(in oklab, var(--chart-1) ${p}%, var(--muted))`,
);
const plain = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });
const valid = (p: Place) =>
  Number.isFinite(p.lat) &&
  Number.isFinite(p.lng) &&
  Math.abs(p.lat) <= 90 &&
  Math.abs(p.lng) <= 180;

type Box = { left: number; right: number; top: number; bottom: number };
const overlaps = (a: Box, b: Box) =>
  a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

/**
 * Where each pin's label goes: right of the pin, unless that would overlap a label already
 * placed or run off the map; then left, above or below. Widths are estimated from the
 * 13px font, close enough to keep labels apart.
 */
function placeLabels(pins: Pin[], project: GeoProjection, width: number, height: number) {
  const placed: Box[] = [];
  const out: {
    pin: Pin;
    x: number;
    y: number;
    label: { x: number; y: number; anchor: "start" | "end" | "middle" };
  }[] = [];
  for (const pin of pins) {
    const xy = project([pin.lng, pin.lat]);
    if (!xy) continue;
    const [x, y] = xy;
    const w = (pin.label ?? pin.name).length * 7.2;
    const options = [
      {
        x: 9,
        y: 4.5,
        anchor: "start" as const,
        box: { left: x + 9, right: x + 9 + w, top: y - 9, bottom: y + 7 },
      },
      {
        x: -9,
        y: 4.5,
        anchor: "end" as const,
        box: { left: x - 9 - w, right: x - 9, top: y - 9, bottom: y + 7 },
      },
      {
        x: 0,
        y: -10,
        anchor: "middle" as const,
        box: { left: x - w / 2, right: x + w / 2, top: y - 24, bottom: y - 8 },
      },
      {
        x: 0,
        y: 19,
        anchor: "middle" as const,
        box: { left: x - w / 2, right: x + w / 2, top: y + 6, bottom: y + 22 },
      },
    ];
    const inside = (b: Box) => b.left >= 0 && b.right <= width && b.top >= 0 && b.bottom <= height;
    const pick =
      options.find((o) => inside(o.box) && !placed.some((p) => overlaps(p, o.box))) ??
      options.find((o) => inside(o.box)) ??
      options[0];
    placed.push(pick.box);
    out.push({ pin, x, y, label: { x: pick.x, y: pick.y, anchor: pick.anchor } });
  }
  return out;
}

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setWidth(el.clientWidth);
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setWidth(Math.round(entry.contentRect.width));
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}

/**
 * A map of countries, places and routes. countries shades each by its value ({ name:
 * value } or [{ name, value, label? }]); highlight outlines countries without a value;
 * pins mark places by lat and lng; routes join two pins (by name) or places, along the
 * great circle. focus zooms to countries; without it the map fits the pins, or shows
 * the world. A country is named as the outlines name it ("United States of America"), by
 * a common alias ("USA"), or by its ISO code ("US", "USA", "840"). Names it can't place
 * are listed under the map, so the owner sees them.
 */
export function WorldMap({
  countries,
  highlight,
  pins,
  routes,
  focus,
  projection = "natural-earth",
  legend,
  format = (n) => plain.format(n),
  height,
  caption,
  className,
}: {
  countries?: Record<string, number> | { name: string; value: number; label?: string }[];
  highlight?: string[];
  pins?: Pin[];
  routes?: Route[];
  focus?: string[];
  projection?: "natural-earth" | "equal-earth" | "mercator";
  legend?: string;
  format?: (value: number) => string;
  height?: number;
  caption?: ReactNode;
  className?: string;
}) {
  const [ref, width] = useWidth<HTMLDivElement>();

  const model = useMemo(() => {
    const unmatched: string[] = [];
    const values = new Map<Country, { value: number; label?: string }>();
    const entries = Array.isArray(countries)
      ? countries
      : Object.entries(countries ?? {}).map(([name, value]) => ({ name, value, label: undefined }));
    for (const e of entries) {
      const c = find(e.name);
      if (c && Number.isFinite(e.value)) values.set(c, { value: e.value, label: e.label });
      else unmatched.push(e.name);
    }
    const marked = new Set<Country>();
    for (const name of highlight ?? []) {
      const c = find(name);
      if (c) marked.add(c);
      else unmatched.push(name);
    }
    const focused: Country[] = [];
    for (const name of focus ?? []) {
      const c = find(name);
      if (c) focused.push(c);
      else unmatched.push(name);
    }
    // A route names its ends as the pins are named. The loose match (case, accents,
    // punctuation) is only a fallback, and only for names it leaves something of: "東京"
    // and "大阪" both loosen to nothing.
    const exact = new Map<string, Pin>();
    const loose = new Map<string, Pin>();
    const shown: Pin[] = [];
    for (const p of pins ?? []) {
      if (valid(p)) {
        exact.set(p.name, p);
        if (normal(p.name)) loose.set(normal(p.name), p);
        shown.push(p);
      } else unmatched.push(p.name);
    }
    const resolve = (end: string | Place) =>
      typeof end === "string"
        ? (exact.get(end) ?? (normal(end) ? loose.get(normal(end)) : undefined))
        : valid(end)
          ? end
          : undefined;
    const lines: { from: Place; to: Place; route: Route }[] = [];
    for (const r of routes ?? []) {
      const from = resolve(r.from);
      const to = resolve(r.to);
      if (from && to) lines.push({ from, to, route: r });
      else
        unmatched.push(
          r.label ??
            `${typeof r.from === "string" ? r.from : "a place"} to ${typeof r.to === "string" ? r.to : "a place"}`,
        );
    }
    const nums = [...values.values()].map((v) => v.value);
    const min = Math.min(...nums);
    const max = Math.max(...nums);
    const shade = (v: number) =>
      SHADES[max > min ? Math.min(4, Math.floor(((v - min) / (max - min)) * 5)) : 4];
    return { unmatched, values, marked, focused, shown, lines, min, max, shade };
  }, [countries, highlight, focus, pins, routes]);

  // The world (without Antarctica) is about twice as wide as it is tall; a region is
  // squarer.
  const regional = model.focused.length > 0 || model.shown.length > 0 || model.lines.length > 0;
  const h =
    height ??
    Math.round(Math.min(520, Math.max(regional ? 280 : 200, width * (regional ? 0.62 : 0.5))));
  const drawn = useMemo(() => {
    if (width <= 0) return null;
    const p: GeoProjection =
      projection === "mercator"
        ? geoMercator()
        : projection === "equal-earth"
          ? geoEqualEarth()
          : geoNaturalEarth1();
    const pad = 16;
    const extent: [[number, number], [number, number]] = [
      [pad, pad],
      [width - pad, h - pad],
    ];
    // Antarctica stays off a business map unless the data names it.
    const land = world.features.filter(
      (f) => f.id !== "010" || model.values.has(f as Country) || model.marked.has(f as Country),
    );
    const points: [number, number][] = [
      ...model.shown.map((x) => [x.lng, x.lat] as [number, number]),
      ...model.lines.flatMap((l) => [
        [l.from.lng, l.from.lat] as [number, number],
        [l.to.lng, l.to.lat] as [number, number],
      ]),
    ];
    if (model.focused.length > 0) {
      p.fitExtent(extent, { type: "FeatureCollection", features: model.focused });
    } else if (points.length > 0) {
      // The places' stretch of longitude, the short way round: Tokyo to San Francisco
      // crosses the Pacific, so the map turns to centre on it rather than show the world
      // with the route cut in two at its edges.
      const [w, e] = shortestSpan(points.map((x) => x[0]));
      p.rotate([-(w + e) / 2, 0]);
      const lats = points.map((x) => x[1]);
      const [s, n] = [Math.min(...lats), Math.max(...lats)];
      // fitExtent divides by the extent, so one place (or places on top of each other)
      // gets a region around it instead of nothing.
      const box: MultiPoint =
        e - w < 4 && n - s < 4
          ? {
              type: "MultiPoint",
              coordinates: [
                [(w + e) / 2 - 12, (s + n) / 2 - 7],
                [(w + e) / 2 + 12, (s + n) / 2 + 7],
              ],
            }
          : { type: "MultiPoint", coordinates: [...points, [w - 3, s - 2], [e + 3, n + 2]] };
      // Room on the right for pin labels.
      p.fitExtent(
        [
          [pad, pad + 8],
          [width - pad - 96, h - pad - 8],
        ],
        box,
      );
    } else {
      p.fitExtent(extent, { type: "FeatureCollection", features: land });
    }
    const path = geoPath(p);
    return { p, path, land };
  }, [width, h, projection, model]);

  const label = typeof caption === "string" ? caption : (legend ?? "Map");
  return (
    <figure className={["hk-map", className].filter(Boolean).join(" ")}>
      <div ref={ref} className="hk-map-canvas">
        {drawn && (
          <svg width={width} height={h} role="img" aria-label={label}>
            <g>
              {drawn.land.map((f, i) => {
                const c = f as Country;
                const v = model.values.get(c);
                const fill = v
                  ? model.shade(v.value)
                  : model.marked.has(c)
                    ? "color-mix(in oklab, var(--emphasis) 14%, var(--muted))"
                    : "var(--muted)";
                return (
                  <path
                    // biome-ignore lint/suspicious/noArrayIndexKey: the outlines' fixed order
                    key={i}
                    className="hk-map-country"
                    data-value={v ? "" : undefined}
                    data-marked={model.marked.has(c) ? "" : undefined}
                    d={drawn.path(f) ?? undefined}
                    fill={fill}
                  >
                    <title>
                      {v
                        ? `${c.properties.name}: ${v.label ?? format(v.value)}`
                        : c.properties.name}
                    </title>
                  </path>
                );
              })}
            </g>
            <g>
              {model.lines.map(({ from, to, route }, i) => (
                <path
                  // biome-ignore lint/suspicious/noArrayIndexKey: routes in a fixed order
                  key={i}
                  className="hk-map-route"
                  d={
                    drawn.path({
                      type: "LineString",
                      coordinates: [
                        [from.lng, from.lat],
                        [to.lng, to.lat],
                      ],
                    }) ?? undefined
                  }
                  stroke={toneColour[route.tone ?? "emphasis"]}
                  strokeDasharray={route.dashed ? "5 4" : undefined}
                >
                  {route.label && <title>{route.label}</title>}
                </path>
              ))}
            </g>
            <g>
              {placeLabels(model.shown, drawn.p, width, h).map(({ pin, x, y, label }, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: pins in a fixed order
                <g key={i} className="hk-map-pin" transform={`translate(${x},${y})`}>
                  <circle r={5} fill={toneColour[pin.tone ?? "emphasis"]} />
                  <text x={label.x} y={label.y} textAnchor={label.anchor}>
                    {pin.label ?? pin.name}
                  </text>
                  <title>{pin.label ?? pin.name}</title>
                </g>
              ))}
            </g>
          </svg>
        )}
      </div>
      {model.values.size > 0 && (
        <div className="hk-map-legend">
          {legend && <span>{legend}</span>}
          <span>{format(model.min)}</span>
          <span className="hk-map-scale" aria-hidden="true">
            {SHADES.map((s) => (
              <i key={s} style={{ background: s }} />
            ))}
          </span>
          <span>{format(model.max)}</span>
        </div>
      )}
      {/* The map shows the values by shade; this says each one, for a screen reader. */}
      {model.values.size > 0 && (
        <ul className="hk-sr">
          {[...model.values].map(([c, v]) => (
            <li key={c.properties.name}>{`${c.properties.name}: ${v.label ?? format(v.value)}`}</li>
          ))}
        </ul>
      )}
      {model.unmatched.length > 0 && (
        <p className="hk-map-unmatched">Not on the map: {model.unmatched.join(", ")}</p>
      )}
      {caption && <figcaption className="hk-caption">{caption}</figcaption>}
    </figure>
  );
}
