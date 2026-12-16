// Words and lists: Timeline, Findings, Source, Empty, Status, Note, Detail.

import type { ReactNode } from "react";
import { cx, reveal, type StatusTone, type Tone } from "./shared";

/**
 * What happened when, oldest first. mark the events that matter most; tone colours their
 * dot (negative for harm, positive for recovery).
 */
export function Timeline({
  items,
  className,
}: {
  items: { time: ReactNode; title: ReactNode; text?: ReactNode; tone?: Tone; mark?: boolean }[];
  className?: string;
}) {
  return (
    <ol className={cx("hk-timeline", className)}>
      {items.map((e, i) => (
        <li
          // biome-ignore lint/suspicious/noArrayIndexKey: events in a fixed order
          key={i}
          className="hk-event"
          data-tone={e.tone}
          data-mark={e.mark ? "" : undefined}
        >
          <span className="hk-event-time">{e.time}</span>
          <div className="hk-event-body">
            <p className="hk-event-title">{e.title}</p>
            {e.text && <p className="hk-event-text">{e.text}</p>}
          </div>
        </li>
      ))}
    </ol>
  );
}

/**
 * Findings, most important first: what changed (title), why it matters (why), and its
 * source. source.url must be an https address sent in the data; the hub opens it after
 * the reader confirms.
 */
export function Findings({
  items,
  className,
}: {
  items: {
    title: ReactNode;
    why?: ReactNode;
    source?: { label: ReactNode; url: string };
    tag?: ReactNode;
    date?: ReactNode;
  }[];
  className?: string;
}) {
  return (
    <ol className={cx("hk-findings", className)}>
      {items.map((f, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: findings in a fixed order
        <li className="hk-finding" key={i}>
          <div>
            <p className="hk-finding-title">{f.title}</p>
            {f.why && <p className="hk-finding-why">{f.why}</p>}
            {(f.tag || f.date || f.source) && (
              <p className="hk-finding-foot">
                {f.tag && <span className="hk-tag">{f.tag}</span>}
                {f.date && <span>{f.date}</span>}
                {f.source && (
                  <a className="hk-link" href={f.source.url}>
                    {f.source.label}
                  </a>
                )}
              </p>
            )}
          </div>
        </li>
      ))}
    </ol>
  );
}

/** A link to a source the agent sent in the data, styled to match the page. */
export function Source({ url, children }: { url: string; children: ReactNode }) {
  return (
    <a className="hk-link" href={url}>
      {children}
    </a>
  );
}

/** What to show instead of an empty list or chart: one sentence. */
export function Empty({ children, className }: { children: ReactNode; className?: string }) {
  return <p className={cx("hk-empty", className)}>{children}</p>;
}

/** A dot and a word for a state: positive, warning, negative or neutral. */
export function Status({ tone = "neutral", children }: { tone?: StatusTone; children: ReactNode }) {
  return (
    <span className="hk-status" data-tone={tone}>
      {children}
    </span>
  );
}

/** A quiet callout for method, scope or caveats. tone="warning" for something to act on. */
export function Note({
  title,
  tone,
  children,
  className,
}: {
  title?: ReactNode;
  tone?: "warning";
  children: ReactNode;
  className?: string;
}) {
  return (
    <aside className={cx("hk-note", className)} data-tone={tone}>
      {title && <p className="hk-note-title">{title}</p>}
      <div className="hk-note-body">{children}</div>
    </aside>
  );
}

/**
 * One item in full, usually the row selected in a DataTable. With no title it shows empty,
 * one sentence saying what to do.
 */
export function Detail({
  title,
  subtitle,
  fields,
  children,
  empty = "Select a row to see it here.",
  className,
}: {
  title?: ReactNode;
  subtitle?: ReactNode;
  fields?: { label: ReactNode; value: ReactNode }[];
  children?: ReactNode;
  empty?: ReactNode;
  className?: string;
}) {
  if (title === undefined || title === null || title === "") {
    return <section className={cx("hk-detail", "hk-detail-empty", className)}>{empty}</section>;
  }
  return (
    <section className={cx("hk-detail", className)} aria-live="polite">
      <h2 className="hk-detail-title">{title}</h2>
      {subtitle && <p className="hk-detail-subtitle">{subtitle}</p>}
      {fields && fields.length > 0 && (
        <dl className="hk-fields">
          {fields.map((f, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: fields in a fixed order
            <div key={i}>
              <dt>{f.label}</dt>
              <dd>{f.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {children && <div className="hk-detail-body">{children}</div>}
      <button
        type="button"
        className="hk-detail-back"
        onClick={(e) => {
          // Under the list on a phone: back to the row this describes, focus included.
          const split = e.currentTarget.closest(".hk-split");
          const row = split?.querySelector<HTMLElement>('tr[aria-selected="true"]');
          reveal(row ?? split, "center");
          row?.focus({ preventScroll: true });
        }}
      >
        Back to the list
      </button>
    </section>
  );
}
