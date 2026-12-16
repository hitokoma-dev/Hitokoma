## The page's style

Every page has a style. The hub applies its type, colours, spacing and dark mode, so the
page looks right without styling itself. This is the guide for `STYLE`: send that as
`style` to `create_page`. Its own part, with a complete example, is at the end: start
from the example's structure. (`page_guide` with no style lists the styles.)

## Rules for every page

- **Open with the conclusion.** The first thing a reader sees is a full sentence that
  says what this run found, with a number in it: "4 incidents are open, 1 is critical and
  the oldest has run for 3 days", not "Open incidents". The agent's code writes it on
  each run, so put it in the data as `headline` and render it with `Headline`. Keep it
  under 90 characters, about 12 words: the answer, not the whole finding. Detail goes in
  the lead. Write the first one yourself, in the data or the sample you send. An app is
  the exception: its headline is the state of play, worked out on the page, so its data
  has none.
- **Build from blocks** (`hitokoma/blocks`, below). They carry the style. A chart or
  table goes inside a `Section`.
- **Show numbers as shapes** (below), not only as figures and tables.
- **Draw first, list last.** Put a meter, a breakdown or ranked bars above a long table,
  or beside it in a `Grid`, so the reader sees the shape without scrolling.
- **Say each thing once.** The headline is the answer, and the lead adds what it doesn't
  say. No sentence appears twice: a section's lead or a chart's note says something new,
  or is left out. A figure is set large once: beside the headline as a `BigNumber`, or
  in `Stats`, not both, and always with those blocks, not text sizes of your own. Draw a
  series once: a `spark` when its history is a footnote to a figure, a `Trend` when it's
  the evidence, not both. A count drawn in a `Breakdown` or `Meter` isn't listed again in
  `Stats`: `Stats` holds what no panel draws, such as a total over the period, the oldest
  or the worst case.
- **Colours come from the theme,** so they work in dark mode. Pick the page's `accent`
  on `Page`; it's the page's colour, not a verdict. Your own drawing uses the theme's
  colours (see "Drawing your own"). No colours, fonts or font sizes by hand, no shadows
  or tinted cards. Emoji and icons are welcome as content, such as a weather symbol or a
  game's pieces, not as bullets or decoration.
- **One question per section.** Its title names what it shows ("Where the increase came
  from"), its lead says what to notice, and its evidence is one chart, one list or one
  table.
- **Every control changes something you can see.** A filter changes the list and its
  count; totals are recomputed from the rows shown. A what-if control, such as
  "Simulate a 24-hour delay", is welcome when it recomputes what's shown.
- **Words:** plain sentences, sentence case, numbers formatted with `Intl.NumberFormat`
  (dates like "Nov 14"). No "Overview", "Insights" or "Dashboard" headings.

## Blocks

`import { … } from "hitokoma/blocks"`. Every block takes `className` for small
adjustments such as spacing (`mt-6`).

- `Page`: wraps the whole page; gives it its width and margins. `accent` is the page's
  colour. It colours the eyebrow, links and the charts' first series, and isn't a
  verdict. Choose it for the subject, so the pages on one hub look apart:

  | The subject | `accent` |
  | --- | --- |
  | sales, customers, growth, prices | `"blue"` (the default) |
  | systems, jobs, uptime, security | `"teal"` |
  | costs, budgets, time, weather | `"amber"` |
  | people, home, writing, research | `"violet"` |
  | games, places, culture | `"magenta"` |
- `Headline`: `title` (the conclusion, from `data.headline`; an app works its own out),
  optional `eyebrow` (what and when, such as "Cloud costs · October 2026"), `lead` (one
  or two sentences of context), `meta` (a few short facts, as an array), `aside` (one
  figure beside the title, usually a `BigNumber`) and `actions` (controls on the right,
  such as a period filter).
- `BigNumber`: `label`, `value` (a formatted string), optional `detail`, `spark` and
  `tone` (`"positive"` or `"negative"`, only when the colour means good or bad).
- `Stats`: `items` of `{ label, value, detail?, spark? }`, two to four figures in one
  row; `lead` sets the first one large, when it's the figure that matters. `spark` is
  the figure's recent values, oldest first (8 to 30), drawn as a small line under it.
- `Meter`: "x of y": `label`, `value`, `max`, optional `format`, `detail`, `target` (a
  tick, such as a budget's limit) and `tone` (as `Status` takes it, only when the amount
  is good, a warning or bad). Up to 12 it draws one segment for each ("2 of 5 chores
  done").
- `Breakdown`: parts of a whole as one bar, with each part's value and share. `items` of
  `{ label, value, detail?, tone? }` in the order to show them; `format`; `total` names
  the whole ("38 jobs"). When the parts are states the page also shows with `Status`
  (High, Medium, Low; Failed, Late, On time), give each part its `Status` tone, so the
  colours agree. Parts that are kinds (causes, channels) take no tone and get the series
  colours. Beside red or amber parts, a magenta or amber accent is hard to tell apart.
- `Sparkline`: `values` as a small line, for a `DataTable` column's `format` or your own
  layout.
- `Change`: `value` (a percentage such as 12.5), `period` ("vs. last week"),
  `upIsGood` (default true). An arrow and a colour for up or down; use it in a `detail`.
- `Section`: `title`, optional `eyebrow`, `lead`, `meta` (a quiet note on the right of
  its header, such as "Unweighted value"), and `layout="full"` to give wide evidence the
  whole width. Its children are the evidence. In the report and monitor styles each
  section is a panel.
- `Grid`: sections side by side on wide screens, stacked on phones. `columns` is `"2"`,
  `"3"`, `"2:1"` (the first twice as wide) or `"1:2"`. Pair a chart with the list it
  explains, or two small panels that belong together.
- `RankedBars`: `items` of `{ label, value, detail? }` (values of zero or more), drawn
  largest first; `format` turns a value into text; `max` fixes the scale (100 for
  percentages); `highlight` names the bar that matters (the largest by default);
  `caption` says what the bars measure.
- `Timeline`: `items` of `{ time, title, text?, tone?, mark? }`, oldest first; `mark`
  the events that matter, `tone` `"negative"` for harm and `"positive"` for recovery.
- `Findings`: `items` of `{ title, why?, source?: { label, url }, tag?, date? }`, most
  important first: what changed, why it matters, and where it comes from.
- `Trend`: a chart over time. `data`, `x` (the time field), and `y` (one series) or
  `series` (`[{ key, label, muted? }]`, several, with a legend: give `muted: true` to one
  that's only there to compare, such as the previous period or a target, so it's grey;
  the first one not muted takes the page's accent, so list the one that matters first);
  `kind` `"line"` (the default), `"area"` or `"bar"`; `format` for the axis and tooltip;
  `highlight` (a function of a row) marks the bars that matter (one series of bars
  without it marks the latest, with its value); `reference` (`{ value, label }`) draws a
  target line; `caption` says what it shows; `note` is a one-line takeaway the headline
  doesn't already give ("Oct closed at €258,000, 7.5% above target"), or nothing.
- `DataTable`: a table people read and work through. `rows`, `rowKey` (the field that
  identifies a row), `columns` of `{ key, label, align?, format?, order? }`
  (`format(value, row)` returns text or a `Source` link; `order` lists ranked labels
  from first to last, such as `["critical", "high", "medium", "low"]`, so the column sorts
  and filters by rank, not A to Z); `sortBy` (`{ key, desc? }`); `search` (the columns
  a search box looks in); `filters` (the columns that get a select); `selected` and
  `onSelect` to pick a row; `empty`; `caption`. Headers sort on click, numbers align
  right, and a count says how many rows show. On a phone a table too wide for the screen
  becomes one block per row, titled by its first column and with each other value under
  its label, and sorts from a menu whose first choice puts back the page's own order: put
  the column that names the row first, and give columns text labels.
- `Split`: the main content with a panel beside it (`aside`), which stays in view on wide
  screens and sits below on phones, where selecting a row brings it into view;
  `side="left"` for inputs that drive the content.
- `Detail`: the panel for one item: `title`, `subtitle`, `fields` (`[{ label, value }]`)
  and children for longer text. With no `title` it shows `empty`, one sentence.
- `Status`: a dot and a word for a state, `tone` `"positive"`, `"warning"`, `"negative"`
  or `"neutral"`: `<Status tone="warning">Late</Status>`.
- `Compare`: options side by side. `options` of `{ name, recommended?, values }`, the
  values numbers, text, or true/false (shown as Yes/No); `criteria` of
  `{ key, label, better?, format? }`, where `better` (`"higher"` or `"lower"`) marks each
  criterion's best option. On a phone the options follow one another.
- `Schedule`: time windows on lanes: shifts, job runs, deliveries, a production plan.
  `lanes` of `{ key, label, detail? }`, `items` of `{ lane, start, end, label?, tone? }`,
  and `from` and `to`. Every time is an ISO timestamp with its zone (`Z` or `+01:00`);
  `timeZone` sets the zone the labels are read in (such as `"UTC"`), and `now` draws a
  line. Overlapping items stack. On a phone each lane's name sits above its track, so
  keep item labels short.
- `Note`: a quiet callout for method, scope or caveats; `title`, `tone="warning"`.
- `Source`: `url` and children; a link to a source in your own layout.
- `AnswerButton`: `action` (a short name such as `"acknowledge"`) and `item` (a value from
  the data, such as the row's `id`), and children for its label. When the page's owner
  clicks it, Hitokoma asks whether to send that answer to the agent, which handles it on
  its next run and usually shows the result in the data ("Acknowledged"). Once sent, the
  button says so. Put it where the owner decides: a table's column, or a `Detail` panel.
  Once the data says the item is handled, show that in place of the button
  (`item.acknowledged ? <p>Acknowledged</p> : <AnswerButton …>`): the button is for items
  still open. On a page shared by link the button is shown disabled, because only the
  owner answers.
- `Empty`: one sentence to show instead of an empty list or chart.
- **Controls:** a native `<select className="hk-select">`, `<input className="hk-input">`
  or `<button className="hk-button">` matches the page. Label every control.

## Show numbers as shapes

Pick the block from what the numbers are. The first ones need no history.

| The numbers | The block |
| --- | --- |
| a count of a total: done, spent, filled | `Meter` |
| parts of a whole: by state, cause or kind | `Breakdown` |
| a ranking: the largest or worst few | `RankedBars` |
| where things are: countries, offices, routes | `WorldMap` |
| a figure's recent history | `spark` on its `Stats` item or `BigNumber` |
| a history worth its own panel | `Trend` |
| this period against the last | `Trend` with `series`, the last period `muted` |
| when things ran or are due | `Schedule` |

Send a history in `sample_data` only when the agent's code can send it on every run.

## Maps

`import { WorldMap } from "hitokoma/map"`, when where things are matters: suppliers and
routes, offices, customers or sales by country. It draws offline, from country outlines
that come with Hitokoma, in the page's accent.

- `countries`: values by country, shaded from light to the accent: `{ "Germany": 12 }`
  or `[{ name, value, label? }]`. A country can be named as people write it ("USA",
  "Czech Republic") or by its ISO code ("US", "USA", "840").
- `pins`: places, `[{ name, lat, lng, label?, tone? }]`. Send `lat` and `lng` in the data;
  don't look them up in the page.
- `routes`: `[{ from, to, label?, tone?, dashed? }]`, each end a pin's name or
  `{ lat, lng }`; `dashed` for planned or at-risk routes.
- `highlight` outlines countries, `focus` zooms to them (otherwise the map fits the
  pins, or shows the world), `legend` names what the shading counts, `format` writes
  values, and `caption` says what the map shows.
- Names the map can't place are listed under it: fix them in the data.

## Drawing your own

When no block fits (a game board, a gauge, a floor plan, a calendar grid), draw it with
inline SVG and a `viewBox`, so it scales with the page, or with Tailwind boxes. Colour it
from the theme: `var(--chart-1)` to `var(--chart-5)` and `var(--emphasis)` in SVG props,
or classes such as `bg-chart-2`, `bg-chart-3/15` and `fill-chart-1`. Text stays in
`text-emphasis` or the text colours: the series colours are for marks, too light to read.
`--chart-1` is the page's accent; use the others in order.

A `<canvas>` can't read `var(--chart-1)`. Give it `style={{ color: "var(--chart-1)" }}`,
draw with `getComputedStyle(canvas).color`, and draw again when
`matchMedia("(prefers-color-scheme: dark)")` changes, so it follows dark mode.

## Charts and tables

Use the blocks above and `DataTable` first. When they don't cover what you need, use
Recharts or a table inside a `Section`, following these rules.

- **Charts:** a fixed-height container that includes the axes (`h-64`), right margin
  (`margin={{ right: 24 }}`), a horizontal grid only (`<CartesianGrid vertical={false} />`),
  no axis lines (`axisLine={false} tickLine={false}`), and a `Tooltip`. Marks use
  `var(--chart-1)` for what the story is about and `var(--chart-muted)` for the rest;
  with several series, `--chart-1` to `--chart-5` in order and a legend. Bars at most
  24 px wide (`barSize={24}`). Never two y-axes; avoid pies. Put a one-line `caption`
  under it: `<p className="hk-caption">Daily spend, last 30 days</p>`.
- **Tables:** shadcn's `table` with `@tanstack/react-table` for sorting. Right-align
  numbers, muted header text, no stripes, `Status` or badges only for categories.

