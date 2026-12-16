// The conclusion and the figures: Headline, BigNumber, Change, Stats, Sparkline.

import {
  type CSSProperties,
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { cx, plain, type Tone } from "./shared";

/**
 * How many times a figure has changed since the page first rendered it. The figure is
 * drawn again under a new key each time, with data-fresh, so it shows one wash that says
 * "this just changed" (styles.css; none under reduced motion). Only text and numbers are
 * compared: an element is new on every render.
 */
function useChanged(value: unknown) {
  const [count, setCount] = useState(0);
  const last = useRef(value);
  useEffect(() => {
    if (last.current !== value && (typeof value === "string" || typeof value === "number")) {
      setCount((c) => c + 1);
    }
    last.current = value;
  }, [value]);
  return count;
}

/** A figure that washes once when it changes; see useChanged. */
function Fresh({ value }: { value: ReactNode }) {
  const changed = useChanged(value);
  return (
    <span key={changed} className="hk-fresh" data-fresh={changed ? "" : undefined}>
      {value}
    </span>
  );
}

/**
 * The page's opening: its conclusion as the title, set large. Send the title as data
 * (data.headline), so it says what this run found. aside holds one figure beside it,
 * usually a BigNumber; actions holds controls such as a period filter, on the right.
 */
export function Headline({
  eyebrow,
  title,
  lead,
  meta,
  aside,
  actions,
  className,
}: {
  eyebrow?: ReactNode;
  title: ReactNode;
  lead?: ReactNode;
  meta?: ReactNode[];
  aside?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  // A headline is sent as data, so its length varies from run to run. Long sentences step
  // down in size rather than running to nine lines.
  const length = typeof title === "string" ? title.length : 0;
  const size = length > 140 ? "longest" : length > 90 ? "longer" : length > 60 ? "long" : undefined;
  return (
    <header className={cx("hk-headline", className)} data-length={size}>
      <div>
        {eyebrow && <p className="hk-eyebrow">{eyebrow}</p>}
        <h1 className="hk-title">
          <Fresh value={title} />
        </h1>
        {lead && <p className="hk-lead">{lead}</p>}
        {meta && meta.length > 0 && (
          <p className="hk-meta">
            {meta.map((m, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: a fixed list of short facts
              <span key={i}>{m}</span>
            ))}
          </p>
        )}
      </div>
      {actions && <div className="hk-headline-actions">{actions}</div>}
      {aside && <div className="hk-headline-aside">{aside}</div>}
    </header>
  );
}

/**
 * Shrinks an element's text until it fits its width on one line, and again whenever the
 * width changes. Big figures vary in length from run to run, so no fixed size fits all.
 */
function useFitWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    let width = -1;
    const fit = () => {
      el.style.fontSize = "";
      const ratio = el.clientWidth / el.scrollWidth;
      if (ratio < 1) {
        const fitted = Math.floor(Number.parseFloat(getComputedStyle(el).fontSize) * ratio);
        // Never below 24px: a figure that still doesn't fit wraps instead.
        el.style.fontSize = `${Math.max(24, fitted)}px`;
      }
    };
    fit();
    // Refit when the width changes, not the height: the fit itself changes the height.
    const observer = new ResizeObserver(([entry]) => {
      if (entry && entry.contentRect.width !== width) {
        width = entry.contentRect.width;
        fit();
      }
    });
    observer.observe(el);
    document.fonts?.ready.then(fit);
    return () => observer.disconnect();
  });
  return ref;
}

/**
 * One figure that answers the reader's question, very large. spark is its recent values,
 * oldest first, drawn as a small line under it.
 */
export function BigNumber({
  label,
  value,
  detail,
  tone,
  spark,
  className,
}: {
  label: ReactNode;
  value: ReactNode;
  detail?: ReactNode;
  tone?: Tone;
  spark?: number[];
  className?: string;
}) {
  const fit = useFitWidth<HTMLParagraphElement>();
  return (
    <div className={className}>
      <p className="hk-number-label">{label}</p>
      <p
        ref={fit}
        className={cx(
          "hk-number-value",
          tone === "positive" && "hk-up",
          tone === "negative" && "hk-down",
        )}
      >
        <Fresh value={value} />
      </p>
      {spark && <Sparkline values={spark} className="hk-number-spark" />}
      {detail && <p className="hk-number-detail">{detail}</p>}
    </div>
  );
}

/**
 * Up or down against a named period. Colour says whether the change is good, the arrow
 * which way it went. value is a percentage (12.5 for 12.5%), or a count with unit="".
 */
export function Change({
  value,
  period,
  upIsGood = true,
  unit = "%",
}: {
  value: number;
  period?: string;
  upIsGood?: boolean;
  unit?: string;
}) {
  const after = period ? <span className="hk-flat"> {period}</span> : null;
  if (Math.abs(value) < 0.05) {
    return <span className="hk-flat">No change{period ? ` ${period}` : ""}</span>;
  }
  const good = value > 0 === upIsGood;
  const shown = unit === "%" ? Math.abs(value).toFixed(1) : Math.abs(value).toLocaleString("en-US");
  return (
    <span>
      <span className={good ? "hk-up" : "hk-down"}>
        {value > 0 ? "↑" : "↓"} {shown}
        {unit}
      </span>
      {after}
    </span>
  );
}

type Stat = { label: ReactNode; value: ReactNode; detail?: ReactNode; spark?: number[] };

/**
 * Two to four figures in one row, divided by hairlines. lead sets the first one large. An
 * item's spark is its recent values, oldest first, drawn as a small line under the figure.
 */
export function Stats({
  items,
  lead,
  className,
}: {
  items: Stat[];
  lead?: boolean;
  className?: string;
}) {
  const n = Math.max(1, items.length);
  const columns =
    lead && n > 1
      ? `minmax(0, 1.6fr) repeat(${n - 1}, minmax(0, 1fr))`
      : `repeat(${n}, minmax(0, 1fr))`;
  return (
    <section
      className={cx("hk-stats", className)}
      data-lead={lead ? "" : undefined}
      style={{ "--hk-columns": columns } as CSSProperties}
    >
      {items.map((s, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: figures in a fixed order
        <div className="hk-stat" key={i}>
          <p className="hk-stat-label">{s.label}</p>
          <p className="hk-stat-value">
            <Fresh value={s.value} />
          </p>
          {s.spark && <Sparkline values={s.spark} />}
          {s.detail && <p className="hk-stat-detail">{s.detail}</p>}
        </div>
      ))}
    </section>
  );
}

/**
 * Recent values as a small line, oldest first, with no axes: the figure beside it says
 * what they are. The last value gets a dot. It's what Stats and BigNumber draw for spark,
 * and fits a DataTable cell (a column's format) or the page's own layout.
 */
export function Sparkline({
  values,
  format = (n) => plain.format(n),
  className,
}: {
  values: number[];
  format?: (value: number) => string;
  className?: string;
}) {
  const id = `hk-spark-${useId().replace(/[^\w-]/g, "")}`;
  const points = values.filter((v) => typeof v === "number" && Number.isFinite(v));
  const first = points[0];
  const last = points[points.length - 1];
  if (first === undefined || last === undefined || points.length < 2) return null;
  // Not Math.min(...points): a long history would overflow the call stack.
  let lo = first;
  let hi = first;
  for (const v of points) {
    if (v < lo) lo = v;
    if (v > hi) hi = v;
  }
  // Top and bottom keep a little room, so the line and its dot aren't cut at the edges.
  const xy = points.map((v, i) => [
    (i / (points.length - 1)) * 100,
    hi === lo ? 50 : 6 + (1 - (v - lo) / (hi - lo)) * 88,
  ]);
  const line = xy.map(([x, y], i) => `${i ? "L" : "M"}${x?.toFixed(2)} ${y?.toFixed(2)}`).join(" ");
  const [dx, dy] = xy[xy.length - 1] ?? [100, 50];
  return (
    <span
      className={cx("hk-spark", className)}
      role="img"
      aria-label={`${points.length} recent values, from ${format(first)} to ${format(last)}`}
    >
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
        <defs>
          <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" style={{ stopColor: "var(--chart-1)", stopOpacity: 0.22 }} />
            <stop offset="1" style={{ stopColor: "var(--chart-1)", stopOpacity: 0 }} />
          </linearGradient>
        </defs>
        <path d={`${line} L100 100 L0 100 Z`} style={{ fill: `url(#${id})` }} />
        <path className="hk-spark-line" d={line} vectorEffect="non-scaling-stroke" />
      </svg>
      <span className="hk-spark-dot" style={{ left: `${dx}%`, top: `${dy}%` }} />
    </span>
  );
}
