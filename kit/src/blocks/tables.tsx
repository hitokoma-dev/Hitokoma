// Tables: DataTable and Compare, which lay out narrow when they don't fit.

import {
  type ColumnDef,
  flexRender,
  getCoreRowModel,
  getSortedRowModel,
  type SortingState,
  useReactTable,
} from "@tanstack/react-table";
import {
  type ReactNode,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { cx, plain, type Row, reveal, text } from "./shared";

/**
 * Whether a box's content, laid out at its natural width, is too wide for the box: a table
 * on a phone, or in a narrow panel. Blocks then lay it out narrow instead of scrolling it
 * sideways. The width the wide layout needs is measured while it shows, so the narrow
 * layout can't flip it back; the wide one returns once the box is that wide again. A
 * search or filter that leaves narrower rows keeps the narrow layout on purpose: a table
 * that changed shape with each letter typed would be harder to read than either layout.
 * Fonts are different: text first shows in a fallback font, often wider than the page's,
 * so when a font arrives the wide layout is measured again before the next paint.
 */
function useTooWide() {
  const [narrow, setNarrow] = useState(false);
  const isNarrow = useRef(narrow);
  isNarrow.current = narrow;
  const box = useRef<HTMLElement | null>(null);
  const needs = useRef(0);
  const check = useCallback(() => {
    const el = box.current;
    if (!el) return;
    if (isNarrow.current) {
      if (el.clientWidth >= needs.current) setNarrow(false);
    } else if (el.scrollWidth > el.clientWidth + 1) {
      needs.current = el.scrollWidth;
      setNarrow(true);
    }
  }, []);
  // When the box or its content changes size.
  const observer = useRef<ResizeObserver | null>(null);
  const observed = useRef<Element | null>(null);
  const ref = useCallback(
    (el: HTMLElement | null) => {
      observer.current?.disconnect();
      observed.current = null;
      box.current = el;
      if (!el || typeof ResizeObserver === "undefined") return;
      observer.current = new ResizeObserver(check);
      observer.current.observe(el);
    },
    [check],
  );
  // After every render: watch the content element showing now (the narrow and wide
  // layouts may be different elements), and check whether new rows or a longer value
  // still fit the wide layout.
  useLayoutEffect(() => {
    const content = box.current?.firstElementChild ?? null;
    if (observer.current && content !== observed.current) {
      if (observed.current) observer.current.unobserve(observed.current);
      if (content) observer.current.observe(content);
      observed.current = content;
    }
    if (!narrow) check();
  });
  // A width measured in the fallback font is stale once the page's font arrives: show the
  // wide layout again, and the layout effect above measures it before it paints.
  useEffect(() => {
    const fonts = document.fonts;
    if (!fonts) return;
    const retry = () => {
      if (isNarrow.current) setNarrow(false);
      else check();
    };
    fonts.ready.then(retry);
    fonts.addEventListener?.("loadingdone", retry);
    return () => fonts.removeEventListener?.("loadingdone", retry);
  }, [check]);
  return [ref, narrow] as const;
}

/** Split stacks its panel under the list below this width (styles.css agrees). */
const splitStacked = () => !window.matchMedia?.("(min-width: 60rem)").matches;

/**
 * A column of a DataTable. format turns a cell's value into text or a link. order, for
 * labels with a rank such as severity, lists the values from first to last: the column
 * sorts and filters in that order instead of A to Z.
 */
export type DataColumn<T extends Row> = {
  key: keyof T & string;
  label: ReactNode;
  align?: "left" | "right";
  format?: (value: T[keyof T], row: T) => ReactNode;
  order?: string[];
};

const sameSort = (a: SortingState, b: SortingState) =>
  a.length === b.length && a.every((s, i) => s.id === b[i]?.id && s.desc === b[i]?.desc);

// "Owner" reads "every owner", but an acronym such as "CSM" keeps its capitals.
const lowerFirst = (label: string) =>
  /^[A-Z0-9]{2,}\b/.test(label) ? label : label.charAt(0).toLowerCase() + label.slice(1);

/**
 * A table to read and work through. Click a header to sort. search adds a search box over
 * the given columns; filters adds a select per column, from the values in the data. The
 * count says how many rows show. With onSelect, a row can be selected (click or Enter)
 * and selected names it by its rowKey; a selected row that a filter hides is deselected.
 * Numbers are right-aligned unless a column says otherwise.
 */
export function DataTable<T extends Row>({
  rows,
  columns,
  rowKey,
  sortBy,
  search,
  filters,
  selected,
  onSelect,
  empty = "Nothing matches.",
  caption,
  className,
}: {
  rows: T[];
  columns: DataColumn<T>[];
  rowKey: keyof T & string;
  sortBy?: { key: keyof T & string; desc?: boolean };
  search?: (keyof T & string)[];
  filters?: (keyof T & string)[];
  selected?: string | null;
  onSelect?: (key: string | null) => void;
  empty?: ReactNode;
  caption?: ReactNode;
  className?: string;
}) {
  const id = useId();
  const [query, setQuery] = useState("");
  const [chosen, setChosen] = useState<Record<string, string>>({});
  // The order the page chose, which "Page's order" brings back.
  const [pageOrder] = useState<SortingState>(() =>
    sortBy ? [{ id: sortBy.key, desc: sortBy.desc ?? false }] : [],
  );
  const [sorting, setSorting] = useState<SortingState>(pageOrder);

  const options = useMemo(() => {
    const out: Record<string, string[]> = {};
    for (const key of filters ?? []) {
      const values = [...new Set(rows.map((r) => text(r[key])).filter(Boolean))].sort();
      const order = columns.find((c) => c.key === key)?.order;
      // Ranked values first, in their order; anything the page didn't rank after them.
      out[key] = order
        ? [...order.filter((o) => values.includes(o)), ...values.filter((v) => !order.includes(v))]
        : values;
    }
    return out;
  }, [rows, filters, columns]);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    return rows.filter(
      (r) =>
        Object.entries(chosen).every(([k, v]) => !v || text(r[k]) === v) &&
        (!q || (search ?? []).some((k) => text(r[k]).toLowerCase().includes(q))),
    );
  }, [rows, query, chosen, search]);

  // A selection the reader can no longer see is cleared, so the panel never describes a
  // row that isn't in the list.
  useEffect(() => {
    if (selected && onSelect && !shown.some((r) => text(r[rowKey]) === selected)) onSelect(null);
  }, [selected, onSelect, shown, rowKey]);

  const numeric = useMemo(() => {
    const out: Record<string, boolean> = {};
    for (const c of columns) {
      out[c.key] = rows.length > 0 && rows.every((r) => typeof r[c.key] === "number");
    }
    return out;
  }, [rows, columns]);

  const defs = useMemo<ColumnDef<T>[]>(
    () =>
      columns.map((c) => {
        const order = c.order;
        return {
          id: c.key,
          // A ranked column sorts by each value's place in its order. A value it doesn't
          // rank sorts as missing, so it goes last whichever way the column is sorted.
          accessorFn: order
            ? (r: T) => {
                const at = order.indexOf(text(r[c.key]));
                return at < 0 ? undefined : at;
              }
            : (r: T) => r[c.key] as unknown,
          header: () => c.label,
          // Cells show the value itself, never its rank.
          cell: (ctx) =>
            c.format
              ? c.format(ctx.row.original[c.key], ctx.row.original)
              : text(ctx.row.original[c.key]),
          sortUndefined: "last",
          ...(order ? { sortingFn: "basic", sortDescFirst: false } : {}),
        } satisfies ColumnDef<T>;
      }),
    [columns],
  );
  const table = useReactTable({
    data: shown,
    columns: defs,
    state: { sorting },
    onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getRowId: (r) => text(r[rowKey]),
  });
  const right = (key: string) => {
    const c = columns.find((x) => x.key === key);
    return c?.align ? c.align === "right" : numeric[key];
  };
  const filtering = query.trim() !== "" || Object.values(chosen).some(Boolean);
  const labelOf = (key: string) => columns.find((c) => c.key === key)?.label;
  const [wrap, stacked] = useTooWide();
  // Stacked rows have no headers to click, so sorting moves into the toolbar. Its first
  // choice is always the page's own order, so a reader who sorts can go back to it.
  const sorted = sameSort(sorting, pageOrder)
    ? ""
    : sorting[0]
      ? `${sorting[0].id}:${sorting[0].desc ? "desc" : "asc"}`
      : "unsorted";
  const sortControl = stacked && (
    <select
      className="hk-select"
      aria-label="Sort by"
      value={sorted}
      onChange={(e) => {
        const at = e.target.value.lastIndexOf(":");
        const key = e.target.value.slice(0, at);
        setSorting(key ? [{ id: key, desc: e.target.value.slice(at + 1) === "desc" }] : pageOrder);
      }}
    >
      <option value="">Page's order</option>
      {columns.flatMap((c) => {
        const name = typeof c.label === "string" ? c.label : c.key;
        const ranked = c.order && c.order.length > 0 ? c.order : null;
        const [low, high] = ranked
          ? [`${ranked[0]} first`, `${ranked[ranked.length - 1]} first`]
          : numeric[c.key]
            ? ["lowest first", "highest first"]
            : ["A to Z", "Z to A"];
        return [
          <option key={`${c.key}:asc`} value={`${c.key}:asc`}>
            {`${name}, ${low}`}
          </option>,
          <option key={`${c.key}:desc`} value={`${c.key}:desc`}>
            {`${name}, ${high}`}
          </option>,
        ];
      })}
    </select>
  );
  const choose = (el: HTMLElement, key: string | null) => {
    // Found before selecting: the page's render may replace the row it was clicked in.
    const panel = el.closest(".hk-split")?.querySelector(".hk-split-aside");
    onSelect?.(key);
    // On a phone the panel sits under the list: jump to it once it shows the item.
    if (key !== null && splitStacked()) {
      requestAnimationFrame(() => reveal(panel, "start", true));
    }
  };

  return (
    <div className={cx("hk-datatable", className)}>
      {(search || filters || sortControl) && (
        <div className="hk-toolbar">
          {search && (
            <input
              type="search"
              className="hk-input"
              placeholder="Search"
              aria-label="Search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          )}
          {(filters ?? []).map((key) => {
            const label = columns.find((c) => c.key === key)?.label ?? key;
            return (
              <select
                key={key}
                className="hk-select"
                aria-label={typeof label === "string" ? label : key}
                value={chosen[key] ?? ""}
                onChange={(e) => setChosen((c) => ({ ...c, [key]: e.target.value }))}
              >
                <option value="">
                  {typeof label === "string" ? `Every ${lowerFirst(label)}` : "All"}
                </option>
                {options[key]?.map((o) => (
                  <option key={o} value={o}>
                    {o}
                  </option>
                ))}
              </select>
            );
          })}
          {sortControl}
          {(search || filters) && (
            <span className="hk-count" id={`${id}-count`} aria-live="polite">
              {filtering
                ? `${shown.length} of ${rows.length} shown`
                : `${rows.length} ${rows.length === 1 ? "row" : "rows"}`}
            </span>
          )}
        </div>
      )}
      {shown.length === 0 ? (
        <p className="hk-empty">{empty}</p>
      ) : (
        <div className="hk-table-wrap" ref={wrap}>
          <table
            className="hk-table"
            data-stacked={stacked ? "" : undefined}
            aria-describedby={search || filters ? `${id}-count` : undefined}
          >
            {caption && <caption className="hk-caption">{caption}</caption>}
            <thead>
              {table.getHeaderGroups().map((g) => (
                <tr key={g.id}>
                  {g.headers.map((h) => {
                    const sorted = h.column.getIsSorted();
                    return (
                      <th
                        key={h.id}
                        data-align={right(h.id) ? "right" : undefined}
                        aria-sort={
                          sorted === "asc"
                            ? "ascending"
                            : sorted === "desc"
                              ? "descending"
                              : undefined
                        }
                      >
                        <button type="button" onClick={h.column.getToggleSortingHandler()}>
                          {flexRender(h.column.columnDef.header, h.getContext())}
                          <span className="hk-sort" aria-hidden="true">
                            {sorted === "asc" ? "↑" : sorted === "desc" ? "↓" : ""}
                          </span>
                        </button>
                      </th>
                    );
                  })}
                </tr>
              ))}
            </thead>
            <tbody>
              {table.getRowModel().rows.map((r) => {
                const isSelected = selected === r.id;
                return (
                  <tr
                    key={r.id}
                    aria-selected={onSelect ? isSelected : undefined}
                    data-selectable={onSelect ? "" : undefined}
                    tabIndex={onSelect ? 0 : undefined}
                    onClick={
                      onSelect
                        ? (e) => {
                            // A link in the row opens through the hub; it doesn't select.
                            if ((e.target as HTMLElement).closest("a")) return;
                            choose(e.currentTarget, isSelected ? null : r.id);
                          }
                        : undefined
                    }
                    onKeyDown={
                      onSelect
                        ? (e) => {
                            if (e.key === "Enter" || e.key === " ") {
                              e.preventDefault();
                              choose(e.currentTarget, isSelected ? null : r.id);
                            }
                          }
                        : undefined
                    }
                  >
                    {r.getVisibleCells().map((c, i) => (
                      <td key={c.id} data-align={right(c.column.id) ? "right" : undefined}>
                        {stacked && i > 0 && (
                          <span className="hk-cell-label">{labelOf(c.column.id)}</span>
                        )}
                        {flexRender(c.column.columnDef.cell, c.getContext())}
                      </td>
                    ))}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

/**
 * Options side by side against the criteria that decide between them. Each criterion says
 * whether higher or lower is better, and its best option is marked. The recommended option
 * is highlighted. Values are numbers (formatted with the criterion's format), text, or
 * true and false, shown as Yes and No.
 */
export function Compare({
  options,
  criteria,
  className,
}: {
  options: {
    name: string;
    recommended?: boolean;
    values: Record<string, number | string | boolean>;
  }[];
  criteria: {
    key: string;
    label: ReactNode;
    better?: "higher" | "lower";
    format?: (value: number) => string;
  }[];
  className?: string;
}) {
  const best = (key: string, better?: "higher" | "lower") => {
    if (!better) return undefined;
    const values = options
      .map((o) => o.values[key])
      .filter((v): v is number => typeof v === "number");
    if (values.length === 0) return undefined;
    return better === "higher" ? Math.max(...values) : Math.min(...values);
  };
  const shown = (v: number | string | boolean | undefined, format?: (value: number) => string) =>
    typeof v === "number"
      ? format
        ? format(v)
        : plain.format(v)
      : typeof v === "boolean"
        ? v
          ? "Yes"
          : "No"
        : text(v);
  const [wrap, stacked] = useTooWide();
  if (stacked) {
    // Too narrow for the options side by side: each option in turn, with its values.
    return (
      <div className={cx("hk-table-wrap", className)} ref={wrap}>
        <div className="hk-compare-stack">
          {options.map((o) => (
            <section
              key={o.name}
              className="hk-compare-option"
              data-recommended={o.recommended ? "" : undefined}
            >
              <h3 className="hk-compare-name">
                {o.name}
                {o.recommended && <span className="hk-tag hk-recommended">Recommended</span>}
              </h3>
              <dl className="hk-fields">
                {criteria.map((c) => {
                  const v = o.values[c.key];
                  const top = best(c.key, c.better);
                  return (
                    <div key={c.key}>
                      <dt>{c.label}</dt>
                      <dd data-best={typeof v === "number" && v === top ? "" : undefined}>
                        {shown(v, c.format)}
                      </dd>
                    </div>
                  );
                })}
              </dl>
            </section>
          ))}
        </div>
      </div>
    );
  }
  return (
    <div className={cx("hk-table-wrap", className)} ref={wrap}>
      <table className="hk-table hk-compare">
        <thead>
          <tr>
            <th>
              <span className="hk-visually-hidden">Criterion</span>
            </th>
            {options.map((o) => (
              <th key={o.name} data-recommended={o.recommended ? "" : undefined}>
                {o.name}
                {o.recommended && <span className="hk-tag hk-recommended">Recommended</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {criteria.map((c) => {
            const top = best(c.key, c.better);
            return (
              <tr key={c.key}>
                <th scope="row">{c.label}</th>
                {options.map((o) => {
                  const v = o.values[c.key];
                  const isBest = typeof v === "number" && v === top;
                  return (
                    <td
                      key={o.name}
                      data-recommended={o.recommended ? "" : undefined}
                      data-best={isBest ? "" : undefined}
                    >
                      {shown(v, c.format)}
                    </td>
                  );
                })}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
