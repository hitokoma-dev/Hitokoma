// "hitokoma/blocks": parts of a page that look right in every style with no classes of
// their own. Their look lives in styles.css, keyed to the page's style, so the hub can
// improve every page by improving a block. Pages may still pass className to adjust one.
//
// Each family of blocks lives in blocks/; this file is the module pages import, so its
// list below is the module's whole surface (exports.json is built from it).

export { AnswerButton } from "./blocks/answers";
export { Breakdown, Meter, RankedBars, Schedule, Trend } from "./blocks/charts";
export { BigNumber, Change, Headline, Sparkline, Stats } from "./blocks/figures";
export type { Accent } from "./blocks/layout";
export { Grid, Page, Section, Split } from "./blocks/layout";
export type { StatusTone } from "./blocks/shared";
export type { DataColumn } from "./blocks/tables";
export { Compare, DataTable } from "./blocks/tables";
export { Detail, Empty, Findings, Note, Source, Status, Timeline } from "./blocks/text";
