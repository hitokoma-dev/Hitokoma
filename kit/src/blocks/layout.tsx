// The page's frame and how its parts sit: Page, Section, Grid, Split.

import { type ReactNode, useLayoutEffect } from "react";
import { cx } from "./shared";

/** The page's colour: its eyebrow, its charts' first series, its links and focus ring. */
export type Accent = "blue" | "violet" | "teal" | "amber" | "magenta";

/**
 * The whole page: its width and margins. accent is the page's colour, blue unless it says
 * otherwise. It's set on <html>, so what opens outside the page, such as a select's list,
 * takes it too; a colour, not a verdict, so it never means good or bad.
 */
export function Page({
  children,
  accent,
  className,
}: {
  children: ReactNode;
  accent?: Accent;
  className?: string;
}) {
  useLayoutEffect(() => {
    if (!accent || accent === "blue") return;
    const root = document.documentElement;
    root.dataset.accent = accent;
    return () => {
      delete root.dataset.accent;
    };
  }, [accent]);
  return <main className={cx("hk-page", className)}>{children}</main>;
}

/**
 * One part of the argument: a heading that names it and a lead that says what it shows,
 * then the evidence. In the brief style the heading sits beside the evidence on wide
 * screens; layout="full" gives the evidence the whole width. In the report and monitor
 * styles a section is a panel; in an app it holds a group of controls. meta is a quiet
 * note on the right of its header.
 */
export function Section({
  eyebrow,
  title,
  lead,
  meta,
  layout,
  children,
  className,
}: {
  eyebrow?: ReactNode;
  title: ReactNode;
  lead?: ReactNode;
  meta?: ReactNode;
  layout?: "split" | "full";
  children?: ReactNode;
  className?: string;
}) {
  return (
    <section className={cx("hk-section", layout === "full" && "hk-full", className)}>
      <div className="hk-section-head">
        {eyebrow && <p className="hk-eyebrow">{eyebrow}</p>}
        <div className="hk-section-titlebar">
          <h2 className="hk-section-title">{title}</h2>
          {meta && <p className="hk-section-meta">{meta}</p>}
        </div>
        {lead && <p className="hk-section-lead">{lead}</p>}
      </div>
      {children && <div className="hk-section-body">{children}</div>}
    </section>
  );
}

/**
 * Sections side by side on wide screens, stacked on phones. columns is "2", "3", "2:1"
 * (the first twice as wide) or "1:2".
 */
export function Grid({
  columns = "2",
  children,
  className,
}: {
  columns?: "2" | "3" | "2:1" | "1:2";
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cx("hk-grid", className)} data-columns={columns}>
      {children}
    </div>
  );
}

/**
 * A list with a panel beside it: the panel sticks while the list scrolls on wide screens,
 * and sits below the list on phones. side="left" puts the panel first, for inputs that
 * drive what's beside them.
 */
export function Split({
  aside,
  side = "right",
  children,
  className,
}: {
  aside: ReactNode;
  side?: "left" | "right";
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cx("hk-split", className)} data-side={side}>
      <div className="hk-split-main">{children}</div>
      <div className="hk-split-aside">{aside}</div>
    </div>
  );
}
