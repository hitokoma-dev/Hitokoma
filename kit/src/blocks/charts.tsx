// Charts: RankedBars, Meter, Breakdown, Trend and Schedule.

import { type CSSProperties, type ReactElement, type ReactNode, useId, useMemo } from "react";
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  Legend,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { cx, plain, type Row, type StatusTone } from "./shared";

/**
 * Labelled bars, largest first. The bar that matters is drawn in the accent and the rest
 * are muted: highlight names it by label (the largest by default; "none" for none). max
 * fixes the scale, such as 100 for percentages; caption says what the bars measure.
 */
export function RankedBars({
  items,
  format = (n) => plain.format(n),
  max,
  highlight,
  sort = true,
  caption,
  className,
}: {
  items: { label: string; value: number; detail?: ReactNode }[];
  format?: (value: number) => string;
  max?: number;
  highlight?: string;
  sort?: boolean;
  caption?: ReactNode;
  className?: string;
}) {
  const rows = sort ? [...items].sort((a, b) => b.value - a.value) : items;
  const top = max ?? Math.max(0, ...rows.map((r) => r.value));
  const marked = highlight ?? rows[0]?.label;
  return (
    <figure className={className}>
      <div className="hk-bars">
        {rows.map((r) => (
          <div
            className="hk-bar"
            key={r.label}
            data-highlight={r.label === marked ? "" : undefined}
          >
            <span className="hk-bar-label">
              {r.label}
              {r.detail && <small>{r.detail}</small>}
            </span>
            <span className="hk-bar-value">{format(r.value)}</span>
            <span className="hk-bar-track">
              <span
                className="hk-bar-fill"
                style={{
                  display: "block",
                  width: `${top > 0 ? Math.max(0, Math.min(100, (r.value / top) * 100)) : 0}%`,
                }}
              />
            </span>
          </div>
        ))}
      </div>
      {caption && <figcaption className="hk-caption">{caption}</figcaption>}
    </figure>
  );
}

/**
 * How far along something is: value of max, such as chores done or budget spent. Whole
 * numbers up to 12 draw as that many segments ("1 of 5"); larger ones as one bar, with a
 * tick at target if there is one, such as a budget's limit. tone colours the fill as
 * Status colours its dot, only when the amount is good, a warning or bad.
 */
export function Meter({
  label,
  value,
  max,
  format = (n) => plain.format(n),
  detail,
  target,
  tone,
  className,
}: {
  label: ReactNode;
  value: number;
  max: number;
  format?: (value: number) => string;
  detail?: ReactNode;
  target?: number;
  tone?: StatusTone;
  className?: string;
}) {
  const share = (n: number) => (max > 0 ? Math.max(0, Math.min(100, (n / max) * 100)) : 0);
  const segments =
    target === undefined &&
    Number.isInteger(value) &&
    Number.isInteger(max) &&
    max > 0 &&
    max <= 12;
  const text = `${format(value)} of ${format(max)}${target === undefined ? "" : `, target ${format(target)}`}`;
  return (
    <figure className={cx("hk-meter", className)} data-tone={tone}>
      <div className="hk-meter-head">
        <span className="hk-meter-label">{label}</span>
        <span className="hk-meter-value">{text}</span>
      </div>
      {/* The words above say it; the bar only draws it. */}
      <div className="hk-meter-bar" aria-hidden="true">
        {segments ? (
          Array.from({ length: max }, (_, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: one segment per unit, in order
            <span key={i} className="hk-meter-segment" data-on={i < value ? "" : undefined} />
          ))
        ) : (
          <span className="hk-meter-track">
            <span className="hk-meter-fill" style={{ width: `${share(value)}%` }} />
            {target !== undefined && (
              <span className="hk-meter-target" style={{ left: `${share(target)}%` }} />
            )}
          </span>
        )}
      </div>
      {detail && <figcaption className="hk-meter-detail">{detail}</figcaption>}
    </figure>
  );
}

type Part = { label: string; value: number; detail?: ReactNode; tone?: StatusTone };

// Past five parts the bar stops reading: keep the four largest, in their order, and fold
// the rest into "Other".
function fold(items: Part[]): (Part & { other?: boolean })[] {
  if (items.length <= 5) return items;
  const kept = new Set([...items].sort((a, b) => b.value - a.value).slice(0, 4));
  const rest = items.filter((p) => !kept.has(p));
  const shown = items.filter((p) => kept.has(p));
  return [
    ...shown,
    {
      // A part of the data may itself be called "Other".
      label: shown.some((p) => p.label === "Other") ? "The rest" : "Other",
      value: rest.reduce((sum, p) => sum + p.value, 0),
      detail: `${rest.length} more`,
      other: true,
    },
  ];
}

// A toned part takes the colour of a Status dot with that tone (styles.css), so a part
// and the page's dots for the same state agree.
const toneColor: Record<StatusTone, string> = {
  positive: "var(--positive)",
  warning: "var(--warning)",
  negative: "var(--negative)",
  neutral: "var(--muted-foreground)",
};

/**
 * Parts of a whole as one bar, each part in a series colour, and a legend line for each
 * with its value and share. Parts keep the order given; past five, the smallest fold into
 * "Other". tone colours a part as Status colours a state: give parts that are states
 * (High, Medium, Low) the tones their Status dots have, and parts that are kinds (causes,
 * channels) none. total names the whole, such as "5 deploys".
 */
export function Breakdown({
  items,
  format = (n) => plain.format(n),
  total,
  className,
}: {
  items: Part[];
  format?: (value: number) => string;
  total?: ReactNode;
  className?: string;
}) {
  const parts = useMemo(() => {
    let slot = 0;
    return fold(items).map((p) => ({
      ...p,
      color: p.other
        ? "color-mix(in oklab, var(--muted-foreground) 45%, var(--hk-surface, var(--background)))"
        : p.tone && toneColor[p.tone]
          ? toneColor[p.tone]
          : `var(--chart-${Math.min(5, ++slot)})`,
    }));
  }, [items]);
  const sum = parts.reduce((s, p) => s + Math.max(0, p.value), 0);
  const share = (v: number) => {
    const pct = sum > 0 ? (Math.max(0, v) / sum) * 100 : 0;
    return pct > 0 && pct < 1 ? "<1%" : `${Math.round(pct)}%`;
  };
  return (
    <figure className={cx("hk-breakdown", className)}>
      {total && <p className="hk-breakdown-total">{total}</p>}
      <div
        className="hk-breakdown-bar"
        role="img"
        aria-label={parts.map((p) => `${p.label} ${format(p.value)}`).join(", ")}
      >
        {parts
          .filter((p) => p.value > 0)
          .map((p) => (
            <span
              key={p.other ? "\u0000other" : p.label}
              title={`${p.label}: ${format(p.value)} (${share(p.value)})`}
              // As a share of the whole: grow factors that add up to less than 1 would
              // leave the bar part empty.
              style={{ flexGrow: p.value / sum, background: p.color }}
            />
          ))}
      </div>
      <ul className="hk-breakdown-legend">
        {parts.map((p) => (
          <li key={p.other ? "\u0000other" : p.label}>
            <i style={{ background: p.color }} aria-hidden="true" />
            <span className="hk-breakdown-label">
              {p.label}
              {p.detail && <small>{p.detail}</small>}
            </span>
            <span className="hk-breakdown-value">{format(p.value)}</span>
            <span className="hk-breakdown-share">{share(p.value)}</span>
          </li>
        ))}
      </ul>
    </figure>
  );
}

const compactNumber = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 1,
});

/**
 * A chart over time, with the house rules built in. kind is "line" (the default), "area"
 * or "bar". y names one series; series names several, each with a label, drawn in the
 * chart colours in order with a legend: the first takes the page's accent. A muted series
 * is there to compare, such as the previous period, a target or a benchmark: it's drawn
 * in grey and takes no colour from the others. highlight marks the bars that matter (the rest
 * are muted); one series of bars without it marks the latest, the bar for now, and
 * writes its value. reference draws a labelled line, such as a target. format turns
 * values into text for the axis and tooltip. note is a one-line takeaway shown under the
 * chart.
 */
export function Trend<T extends Row>({
  data,
  x,
  y,
  series,
  kind = "line",
  format = (n) => compactNumber.format(n),
  highlight,
  reference,
  caption,
  note,
  height = 256,
  className,
}: {
  data: T[];
  x: keyof T & string;
  y?: keyof T & string;
  series?: { key: keyof T & string; label: string; muted?: boolean }[];
  kind?: "line" | "area" | "bar";
  format?: (value: number) => string;
  highlight?: (row: T) => boolean;
  reference?: { value: number; label: string };
  caption?: ReactNode;
  note?: ReactNode;
  height?: number;
  className?: string;
}) {
  const lines: { key: keyof T & string; label: string; muted?: boolean }[] =
    series ?? (y ? [{ key: y, label: String(y) }] : []);
  // Counts get whole-number ticks: no "0.8 failures".
  const whole = data.every((row) => lines.every((l) => Number.isInteger(Number(row[l.key]))));
  // The series that matter take the chart colours in order, the accent first; a muted one
  // is grey: a light fill for bars and areas, a dashed darker line, which reads on its own.
  let next = 0;
  const slots = lines.map((l) => (l.muted ? null : (next++ % 5) + 1));
  const color = (i: number) => (slots[i] ? `var(--chart-${slots[i]})` : "var(--chart-muted)");
  const stroke = (i: number) => (slots[i] ? `var(--chart-${slots[i]})` : "var(--chart-axis)");
  const dash = (i: number) => (slots[i] ? undefined : "4 4");
  const wash = `hk-trend-${useId().replace(/[^\w-]/g, "")}`;
  // One line or area ends in a dot with its last value beside it: where things stand now.
  // One series of bars marks its last bar the same way, with the value above it.
  // A muted series is grey throughout, so it takes none of the accent's marks.
  const one = lines.length === 1 && !lines[0]?.muted;
  const ends = one && kind !== "bar";
  const latest = one && kind === "bar" && !highlight;
  const last = data.length - 1;
  // Recharts numbers bar labels over the bars it draws, and draws none for a zero or a
  // missing value: the latest bar's label is the last of those, if the latest is drawn.
  const drawnValue = (row: T | undefined) => {
    const v = Number(row?.[lines[0]?.key ?? ""]);
    return Number.isFinite(v) && v !== 0 ? v : null;
  };
  const latestValue = latest ? drawnValue(data[last]) : null;
  const drawn = latestValue === null ? 0 : data.filter((row) => drawnValue(row) !== null).length;
  // Room on the right for half the latest label, which is centred over the last bar.
  const tail = latestValue === null ? 0 : Math.ceil(format(latestValue).length * 4);
  const common = {
    data,
    margin: { top: latest ? 24 : 8, right: ends ? 56 : Math.max(16, tail), bottom: 0, left: 0 },
  };
  const endDot = (p: { cx?: number; cy?: number; index?: number }) =>
    p.index === last && p.cx !== undefined && p.cy !== undefined ? (
      <circle key="end" className="hk-trend-dot" cx={p.cx} cy={p.cy} r={4} />
    ) : (
      <g key={`dot-${p.index}`} />
    );
  const endLabel = (p: {
    x?: number | string;
    y?: number | string;
    value?: unknown;
    index?: number;
  }) =>
    p.index === last && p.value !== null && p.value !== undefined ? (
      <text className="hk-trend-end" x={Number(p.x) + 10} y={Number(p.y)} dy={4}>
        {format(Number(p.value))}
      </text>
    ) : null;
  const barLabel = (p: {
    x?: number | string;
    y?: number | string;
    width?: number | string;
    height?: number | string;
    value?: unknown;
    index?: number;
  }) =>
    latestValue !== null && p.index === drawn - 1 ? (
      <text
        className="hk-trend-end"
        x={Number(p.x) + Number(p.width) / 2}
        // Above the bar's top, which is its lower edge when the value is below zero.
        y={Math.min(Number(p.y), Number(p.y) + Number(p.height)) - 8}
        textAnchor="middle"
      >
        {format(Number(p.value))}
      </text>
    ) : null;
  const axes = [
    <CartesianGrid key="grid" vertical={false} />,
    <XAxis
      key="x"
      dataKey={x as string}
      tickLine={false}
      axisLine={false}
      tickMargin={8}
      minTickGap={16}
    />,
    <YAxis
      key="y"
      tickLine={false}
      axisLine={false}
      width={48}
      allowDecimals={!whole}
      tickFormatter={(v) => format(Number(v))}
    />,
    <Tooltip
      key="tip"
      // Words in the text colour, as in the legend: a muted series' grey is too light to read.
      itemStyle={{ color: "var(--foreground)" }}
      formatter={(v, name) => [format(Number(v)), lines.find((l) => l.key === name)?.label ?? name]}
    />,
    lines.length > 1 ? (
      <Legend
        key="legend"
        // In the order of series, not A to Z; the words in the text colour (styles.css),
        // with the mark beside each carrying its colour.
        itemSorter={(item) => lines.findIndex((l) => l.key === item.dataKey)}
        formatter={(name) => (
          <span className="hk-trend-legend">
            {lines.find((l) => l.key === name)?.label ?? name}
          </span>
        )}
      />
    ) : null,
    reference ? (
      <ReferenceLine
        key="ref"
        y={reference.value}
        stroke="var(--chart-axis)"
        strokeDasharray="4 4"
        // On the left, above the line: the right end is where the last value is written.
        label={{ value: reference.label, position: "insideTopLeft", fill: "var(--chart-axis)" }}
      />
    ) : null,
  ];
  let chart: ReactNode;
  if (kind === "bar") {
    chart = (
      <BarChart {...common}>
        {axes}
        {lines.map((l, i) => (
          <Bar
            key={l.key}
            dataKey={l.key as string}
            fill={color(i)}
            maxBarSize={28}
            radius={[4, 4, 0, 0]}
            label={latest ? barLabel : undefined}
            isAnimationActive={false}
          >
            {highlight && one
              ? data.map((row, j) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: one cell per bar, in order
                  <Cell key={j} fill={highlight(row) ? "var(--chart-1)" : "var(--chart-muted)"} />
                ))
              : latest
                ? data.map((_, j) => (
                    // The bars before now in a lighter accent (styles.css), now in full.
                    // biome-ignore lint/suspicious/noArrayIndexKey: one cell per bar, in order
                    <Cell key={j} fill={j === last ? "var(--chart-1)" : "var(--hk-bar-past)"} />
                  ))
                : null}
          </Bar>
        ))}
      </BarChart>
    );
  } else if (kind === "area") {
    chart = (
      <AreaChart {...common}>
        <defs>
          {lines.map((l, i) => (
            <linearGradient key={l.key} id={`${wash}-${i}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" style={{ stopColor: color(i), stopOpacity: 0.24 }} />
              <stop offset="1" style={{ stopColor: color(i), stopOpacity: 0 }} />
            </linearGradient>
          ))}
        </defs>
        {axes}
        {lines.map((l, i) => (
          <Area
            key={l.key}
            dataKey={l.key as string}
            type="monotone"
            stroke={stroke(i)}
            strokeDasharray={dash(i)}
            strokeWidth={2}
            fill={`url(#${wash}-${i})`}
            fillOpacity={1}
            dot={ends ? endDot : false}
            label={ends ? endLabel : undefined}
            isAnimationActive={false}
          />
        ))}
      </AreaChart>
    );
  } else {
    chart = (
      <LineChart {...common}>
        {axes}
        {lines.map((l, i) => (
          <Line
            key={l.key}
            dataKey={l.key}
            type="monotone"
            stroke={stroke(i)}
            strokeDasharray={dash(i)}
            strokeWidth={2}
            dot={ends ? endDot : false}
            label={ends ? endLabel : undefined}
            activeDot={{ r: 4 }}
            isAnimationActive={false}
          />
        ))}
      </LineChart>
    );
  }
  return (
    <figure className={cx("hk-trend", className)}>
      <div style={{ height }}>
        <ResponsiveContainer width="100%" height="100%">
          {chart as ReactElement}
        </ResponsiveContainer>
      </div>
      {note && <p className="hk-trend-note">{note}</p>}
      {caption && <figcaption className="hk-caption">{caption}</figcaption>}
    </figure>
  );
}

type ScheduleTone = "neutral" | "emphasis" | "warning" | "negative" | "positive";

// A time must say its zone: "2026-11-12T14:02:00Z" or "…+01:00". One without is never
// guessed, because the reader's zone and the agent's may differ.
const zoned = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})$/;
const parseTime = (t: string) => (zoned.test(t) ? Date.parse(t) : Number.NaN);

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;
const STEPS = [
  15 * MINUTE,
  30 * MINUTE,
  HOUR,
  2 * HOUR,
  3 * HOUR,
  6 * HOUR,
  12 * HOUR,
  DAY,
  2 * DAY,
  7 * DAY,
];

/**
 * Time windows on lanes: shifts, job runs, deliveries, an assembly plan. Every time is an
 * ISO timestamp with its zone (Z or an offset); from and to set the window, and items
 * outside it are clipped to its edges. Items that overlap in a lane stack. now draws a
 * line; timeZone sets the zone the labels are read in (the reader's by default). In a
 * narrow box, such as a phone, each lane's name sits above its track.
 */
export function Schedule({
  lanes,
  items,
  from,
  to,
  now,
  timeZone,
  caption,
  className,
}: {
  lanes: { key: string; label: ReactNode; detail?: ReactNode }[];
  items: { lane: string; start: string; end: string; label?: string; tone?: ScheduleTone }[];
  from: string;
  to: string;
  now?: string;
  timeZone?: string;
  caption?: ReactNode;
  className?: string;
}) {
  const start = parseTime(from);
  const end = parseTime(to);
  const layout = useMemo(() => {
    if (!(end > start)) return null;
    const span = end - start;
    const step = STEPS.find((s) => span / s <= 10) ?? STEPS[STEPS.length - 1];
    const ticks: number[] = [];
    for (let t = Math.ceil(start / step) * step; t <= end; t += step) ticks.push(t);
    const at = (t: number) => ((Math.min(Math.max(t, start), end) - start) / span) * 100;
    const skipped: string[] = [];
    const rows = new Map<
      string,
      { item: (typeof items)[number]; s: number; e: number; row: number }[]
    >();
    const sorted = [...items].sort((a, b) => parseTime(a.start) - parseTime(b.start));
    for (const item of sorted) {
      const s = parseTime(item.start);
      const e = parseTime(item.end);
      if (Number.isNaN(s) || Number.isNaN(e) || e < s) {
        skipped.push(item.label ?? `${item.start}–${item.end}`);
        continue;
      }
      if (e <= start || s >= end) continue; // wholly outside the window
      const placed = rows.get(item.lane) ?? [];
      // The first sub-row whose last item has ended.
      let row = 0;
      while (placed.some((p) => p.row === row && p.e > s)) row++;
      placed.push({ item, s, e, row });
      rows.set(item.lane, placed);
    }
    return { span, step, ticks, at, rows, skipped };
  }, [items, start, end]);

  if (!layout) {
    return (
      <p className="hk-empty">
        This schedule needs a from and a to, each a time with its zone, such as
        2026-11-12T06:00:00Z.
      </p>
    );
  }
  const label = new Intl.DateTimeFormat("en-GB", {
    timeZone,
    ...(layout.step < DAY
      ? { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }
      : { day: "numeric", month: "short" }),
  });
  const day = new Intl.DateTimeFormat("en-US", { timeZone, month: "short", day: "numeric" });
  const midnight = (t: number) => label.format(t) === "00:00";
  const full = new Intl.DateTimeFormat("en-GB", {
    timeZone,
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  const nowAt = now ? parseTime(now) : Number.NaN;
  const showNow = !Number.isNaN(nowAt) && nowAt >= start && nowAt <= end;
  // A tick label right under "Now" would collide with it.
  const labelled = layout.ticks.filter(
    (t) => !showNow || Math.abs(layout.at(t) - layout.at(nowAt)) > 6,
  );

  return (
    <figure className={cx("hk-schedule", className)}>
      <div className="hk-schedule-scroll">
        <div className="hk-schedule-grid">
          <div className="hk-schedule-corner" />
          <div className="hk-schedule-axis">
            {labelled.map((t) => (
              <span
                key={t}
                // A label near the end sits inside the edge rather than half outside it.
                style={{
                  left: `${layout.at(t)}%`,
                  transform: layout.at(t) > 90 ? "translateX(-100%)" : undefined,
                }}
              >
                {layout.step < DAY && midnight(t) ? day.format(t) : label.format(t)}
              </span>
            ))}
            {!Number.isNaN(nowAt) && nowAt >= start && nowAt <= end && (
              <span
                className="hk-schedule-now-label"
                style={{
                  left: `${layout.at(nowAt)}%`,
                  transform:
                    layout.at(nowAt) > 90
                      ? "translateX(-100%)"
                      : layout.at(nowAt) < 6
                        ? "none"
                        : undefined,
                }}
              >
                Now
              </span>
            )}
          </div>
          {lanes.map((lane) => {
            const placed = layout.rows.get(lane.key) ?? [];
            const height = Math.max(1, ...placed.map((p) => p.row + 1));
            return (
              <div className="hk-schedule-lane" key={lane.key}>
                <div className="hk-schedule-label">
                  <span>{lane.label}</span>
                  {lane.detail && <small>{lane.detail}</small>}
                </div>
                <div className="hk-schedule-track" style={{ "--hk-rows": height } as CSSProperties}>
                  {layout.ticks.map((t) => (
                    <i key={t} className="hk-schedule-tick" style={{ left: `${layout.at(t)}%` }} />
                  ))}
                  {!Number.isNaN(nowAt) && nowAt >= start && nowAt <= end && (
                    <i className="hk-schedule-now" style={{ left: `${layout.at(nowAt)}%` }} />
                  )}
                  {placed.map(({ item, s, e, row }, i) => (
                    <span
                      // biome-ignore lint/suspicious/noArrayIndexKey: items in a fixed order
                      key={i}
                      className="hk-schedule-item"
                      data-tone={item.tone ?? "neutral"}
                      title={`${item.label ?? ""} ${full.format(s)}–${full.format(e)}`.trim()}
                      style={{
                        left: `${layout.at(s)}%`,
                        width: `${Math.max(0.5, layout.at(e) - layout.at(s))}%`,
                        top: `calc(${row} * var(--hk-row) + 0.25rem)`,
                      }}
                    >
                      {item.label}
                    </span>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      </div>
      {layout.skipped.length > 0 && (
        <p className="hk-caption">
          Not shown, because their times have no zone: {layout.skipped.join(", ")}
        </p>
      )}
      {caption && <figcaption className="hk-caption">{caption}</figcaption>}
    </figure>
  );
}
