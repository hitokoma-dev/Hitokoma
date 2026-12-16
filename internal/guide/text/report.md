## Style: report

**For a page that argues a case with evidence:** a monthly or quarterly review, an
analysis with several findings, the figures behind a recommendation. The reader wants
the conclusion first, then each part of the evidence in order, with the exact numbers
available. Sections are numbered and use the full width.

### How a report is built

1. **`Headline`:** the conclusion as `title` (from `data.headline`), what and when as
   `eyebrow`, and one or two sentences of context as `lead`.
2. **`Stats`** right under it: the three or four figures the review is about, each with
   a `Change` against the last period. Or one `BigNumber` in the headline's `aside`, if
   one figure answers the question.
3. **Three to five `Section`s,** in the order of the argument, each a panel answering
   one question, its evidence chosen from what the numbers are: a `Trend` for how
   something moved (with a `note` for the takeaway), a `Breakdown` for the parts of a
   total, `RankedBars` for what contributed most, a `WorldMap` for where, a `DataTable`
   for the exact figures by team, region or product. Put two panels that belong together
   side by side in a `Grid`.
4. **`Findings`** for what to do, each linked to its source, and a `Note` saying how
   the numbers were measured and what they leave out.

Sections are numbered by the page, so don't number their titles.

### The example

A quarterly sales review: the conclusion, the quarter's figures, bookings against
target, the regions in detail, and what to do next.

```tsx
import { usePageData } from "hitokoma";
import {
  Breakdown, Change, DataTable, Findings, Grid, Headline, Note, Page, Section, Stats, Trend,
} from "hitokoma/blocks";

type Region = { region: string; bookings: number; deals: number; win_rate: number };
type Data = {
  headline: string;
  summary: string;
  quarter: string;
  bookings: number;
  bookings_change: number;
  win_rate: number;
  win_rate_change: number;
  cycle_days: number;
  cycle_change: number;
  by_month: { month: string; bookings: number; target: number }[];
  regions: Region[];
  actions: { title: string; why: string; doc: string; doc_url: string }[];
  method: string;
};

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", notation: "compact", maximumFractionDigits: 1 });
const pct = (n: number) => `${n.toFixed(1)}%`;

export default function SalesReview() {
  const data = usePageData<Data>();
  return (
    <Page accent="blue">
      <Headline eyebrow={`Sales · ${data.quarter}`} title={data.headline} lead={data.summary} />

      <Stats
        items={[
          { label: "Bookings", value: usd.format(data.bookings), detail: <Change value={data.bookings_change} period="vs. last quarter" /> },
          { label: "Win rate", value: pct(data.win_rate), detail: <Change value={data.win_rate_change} period="vs. last quarter" /> },
          { label: "Sales cycle", value: `${data.cycle_days} days`, detail: <Change value={data.cycle_change} upIsGood={false} period="vs. last quarter" /> },
        ]}
      />

      <Section title="Bookings against target" meta="Monthly, this quarter">
        <Trend
          data={data.by_month}
          x="month"
          series={[{ key: "bookings", label: "Bookings" }, { key: "target", label: "Target", muted: true }]}
          format={(n) => usd.format(n)}
          note="August fell short; September made it back with the two EMEA deals."
        />
      </Section>

      <Grid columns="2:1">
        <Section title="Where bookings came from" meta="Signed contract value">
          <Breakdown
            total={`${data.regions.length} regions`}
            items={data.regions.map((r) => ({ label: r.region, value: r.bookings, detail: `${r.deals} deals` }))}
            format={(n) => usd.format(n)}
          />
        </Section>
        <Section title="By region" lead="EMEA grew most; North America's win rate slipped.">
          <DataTable
            rows={data.regions}
            rowKey="region"
            sortBy={{ key: "bookings", desc: true }}
            columns={[
              { key: "region", label: "Region" },
              { key: "bookings", label: "Bookings", format: (v) => usd.format(Number(v)) },
              { key: "win_rate", label: "Win rate", format: (v) => pct(Number(v)) },
            ]}
          />
        </Section>
      </Grid>

      <Section title="What to do next" lead="Most important first. Each links to its plan.">
        <Findings
          items={data.actions.map((a) => ({ title: a.title, why: a.why, source: { label: a.doc, url: a.doc_url } }))}
        />
        <Note title="How this was measured">{data.method}</Note>
      </Section>
    </Page>
  );
}
```

Its `sample_data` starts like this:

```json
{
  "headline": "Bookings beat target by 8%, carried by two large EMEA deals",
  "summary": "Q3 closed at $4.2M. Without the two EMEA deals the quarter would have missed by 3%.",
  "quarter": "Q3 2026",
  "bookings": 4200000, "bookings_change": 12.4, "win_rate": 23.5, "win_rate_change": -1.8,
  "cycle_days": 41, "cycle_change": -6.2,
  "by_month": [
    { "month": "Jul", "bookings": 1300000, "target": 1250000 },
    { "month": "Aug", "bookings": 1050000, "target": 1300000 },
    { "month": "Sep", "bookings": 1850000, "target": 1350000 }
  ],
  "regions": [
    { "region": "EMEA", "bookings": 1900000, "deals": 31, "win_rate": 27.1 },
    { "region": "North America", "bookings": 1600000, "deals": 44, "win_rate": 19.8 },
    { "region": "APAC", "bookings": 700000, "deals": 18, "win_rate": 24.0 }
  ],
  "actions": [{ "title": "Add a second solutions engineer in North America", "why": "Deals with a technical review won 2.3 times as often.", "doc": "Hiring plan", "doc_url": "https://docs.example.com/sales-hiring-q4" }],
  "method": "Bookings are signed contract value in the quarter, in USD at the signing date's rate."
}
```
